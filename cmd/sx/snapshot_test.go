package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/sshconfig"
)

// hookWriter calls hook once, before the first write returns, while the
// command that wrote is still counted as running.
type hookWriter struct {
	bytes.Buffer
	hook func()
}

func (w *hookWriter) Write(p []byte) (int, error) {
	if h := w.hook; h != nil {
		w.hook = nil
		h()
	}
	return w.Buffer.Write(p)
}

func snapshotFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(paths.RuntimeDir(), "ssh-config-*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func snapshotSetup(t *testing.T, ssh string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	old := app.SSHProg
	app.SSHProg = filepath.Join(dir, "ssh")
	t.Cleanup(func() { app.SSHProg = old })
	if err := os.WriteFile(app.SSHProg, []byte(ssh), 0o755); err != nil {
		t.Fatal(err)
	}
}

func saveRoute(t *testing.T, gateway, web2 string) {
	t.Helper()
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gateway", Host: gateway},
		{Name: "web1", Host: "192.0.2.11", Groups: []string{"web"}},
		{Name: "web2", Host: web2, Jump: "gateway", Groups: []string{"web"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := sshconfig.Sync(); err != nil {
		t.Fatal(err)
	}
}

func TestGroupKeepsConfiguration(t *testing.T) {
	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("OpenSSH unavailable")
	}
	for _, include := range []bool{false, true} {
		name := "generated file"
		if include {
			name = "include"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("REAL_SSH", sshPath)
			snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exec "$REAL_SSH" "$@"; done
[ "$1" = -F ] || exit 9
"$REAL_SSH" -G "$@" | grep -E '^(hostname|user|proxyjump) '
"$REAL_SSH" -G -F "$2" lab.gateway | sed -n 's/^hostname /gateway /p'
`)
			saveRoute(t, "192.0.2.1", "192.0.2.12")
			user := ""
			if include {
				if _, err := sshconfig.AddInclude(); err != nil {
					t.Fatal(err)
				}
				f, err := os.OpenFile(paths.UserSSHConfig(), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString("Host *\n  User deploy"); err != nil {
					t.Fatal(err)
				}
				f.Close()
				user = "web2 | user deploy\n"
			}
			if out, err := exec.Command(sshPath, "-G", "-F", paths.GeneratedSSHConfig(), "lab.web1").CombinedOutput(); err != nil {
				if bytes.Contains(out, []byte("No user exists for uid")) {
					t.Skip("no local user for ssh")
				}
				t.Fatalf("ssh -G: %v %s", err, out)
			}
			var stderr bytes.Buffer
			out := &hookWriter{hook: func() {
				files := snapshotFiles(t)
				if len(files) == 0 {
					t.Error("no snapshot during the run")
				}
				for _, p := range files {
					if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
						t.Errorf("%s: %v %v", p, st, err)
					}
				}
				saveRoute(t, "203.0.113.1", "203.0.113.99")
			}}
			code := run(strings.Fields("run -t lab -P 1 -g web -- hostname"), out, &stderr)
			got := out.String()
			if code != 0 || strings.Contains(got, "203.0.113.") {
				t.Fatalf("exit %d\n%s%s", code, got, stderr.String())
			}
			for _, want := range []string{"web1 | hostname 192.0.2.11\n", "web2 | hostname 192.0.2.12\n",
				"web2 | proxyjump lab.gateway\n", "web2 | gateway 192.0.2.1\n", user} {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in\n%s", want, got)
				}
			}
			if left := snapshotFiles(t); len(left) != 0 {
				t.Errorf("snapshot left: %v", left)
			}
		})
	}
}

func TestSnapshotRemoved(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo started
for arg in "$@"; do
	case $arg in fail) exit 3;; hang) exec sleep 30;; esac
done
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	for _, tc := range []struct {
		args string
		sig  bool
		want int
	}{
		{"--hosts web1 -- ok", false, 0},
		{"--hosts web1 -- fail", false, 1},
		{"-T 1 --hosts web1 -- hang", false, 1},
		{"--hosts web1 -- hang", true, 1},
		{"--preset missing --hosts web1 -- ok", false, exitNotRun},
	} {
		var stderr bytes.Buffer
		out := &hookWriter{}
		if tc.sig {
			out.hook = func() {
				if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
					t.Error(err)
				}
			}
		}
		if code := run(strings.Fields("run -t lab "+tc.args), out, &stderr); code != tc.want {
			t.Errorf("%s: exit %d, want %d: %s%s", tc.args, code, tc.want, out.String(), stderr.String())
		}
		entries, err := os.ReadDir(paths.RuntimeDir())
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "ssh-config-") {
				t.Errorf("%s: snapshot left: %s", tc.args, e.Name())
			}
		}
	}
}

func TestSnapshotWithSpaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run time"))
	path, remove, err := sshconfig.Snapshot("lab", &config.HostsFile{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(path, " ") {
		t.Errorf("unsafe ProxyJump path %q", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	remove()
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("snapshot cleanup: %v", err)
	}
}

func setupCopy(t *testing.T, ssh, scp string) {
	t.Helper()
	snapshotSetup(t, ssh)
	old := app.SCPProg
	app.SCPProg = filepath.Join(paths.Home(), "scp")
	t.Cleanup(func() { app.SCPProg = old })
	if err := os.WriteFile(app.SCPProg, []byte(scp), 0o755); err != nil {
		t.Fatal(err)
	}
	saveRoute(t, "192.0.2.1", "192.0.2.12")
}

func TestCopyKeepsConfiguration(t *testing.T) {
	if os.Getenv("SX_TEST_COPY_SYNC") == "1" {
		saveRoute(t, "203.0.113.1", "203.0.113.99")
		return
	}
	t.Setenv("SX_TEST_BIN", os.Args[0])
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("OpenSSH unavailable")
	}
	if out, err := exec.Command(ssh, "-G", "-F", "/dev/null", "lab.web2").CombinedOutput(); err != nil {
		if bytes.Contains(out, []byte("No user exists for uid")) {
			t.Skip("no local user for ssh")
		}
		t.Fatalf("ssh -G: %v %s", err, out)
	}
	t.Setenv("REAL_SSH", ssh)
	for _, mode := range []string{"generated", "include"} {
		t.Run(mode, func(t *testing.T) {
			setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && [ "$2" = -F ] && echo "$3" > "$HOME/probe"
`, `#!/bin/sh
set -eu
cfg="$HOME/.ssh/config"
if [ "$1" = -F ]; then cfg=$2; fi
route() {
	"$REAL_SSH" -G -F "$cfg" lab.web2 | grep -E '^(hostname|proxyjump|port) '
	"$REAL_SSH" -G -F "$cfg" lab.gateway | sed -n 's/^hostname /gateway /p'
}
route
SX_TEST_COPY_SYNC=1 "$SX_TEST_BIN" -test.run=^TestCopyKeepsConfiguration$ >/dev/null
route
[ "$(cat "$HOME/probe")" = "$cfg" ]
`)
			user, port := "Host *\n  Port 2222\n", "22"
			if mode == "include" {
				user = "Include " + paths.GeneratedSSHConfig() + "\n" + user
				port = "2222"
			}
			if err := os.MkdirAll(filepath.Dir(paths.UserSSHConfig()), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.UserSSHConfig(), []byte(user), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			code := run(strings.Fields("cp -t lab web2:/first web2:/second ."), &out, &stderr)
			if code != 0 {
				t.Errorf("exit %d: %s", code, stderr.String())
			}
			for _, want := range []string{"hostname 192.0.2.12", "proxyjump lab.gateway", "gateway 192.0.2.1", "port " + port} {
				if strings.Count(out.String(), want+"\n") != 2 {
					t.Errorf("want %q twice in\n%s", want, out.String())
				}
			}
			if left := snapshotFiles(t); len(left) != 0 {
				t.Errorf("snapshot left: %v", left)
			}
		})
	}
}

func TestCopySnapshotCleanup(t *testing.T) {
	setupCopy(t, `#!/bin/sh
if [ "$STAGE" = probe ]; then
	[ "$2" = -F ] && [ -f "$3" ] || exit 9
	kill -TERM "$PPID"
	exec sleep 30
fi
`, `#!/bin/sh
[ "$1" = -F ] && [ -f "$2" ] && [ -S "$SX_ASKPASS_SOCK" ] || exit 9
[ "$2" != "$LIVE" ] || exit 9
echo started
case "$STAGE" in
	ok) exit 0 ;;
	fail) exit 7 ;;
	probe) exit 8 ;;
	*) kill -"$STAGE" "$PPID"; exec sleep 30 ;;
esac
`)
	t.Setenv("LIVE", paths.GeneratedSSHConfig())
	for _, tc := range []struct {
		stage string
		want  int
	}{
		{"ok", 0}, {"fail", 7}, {"probe", exitNotRun}, {"INT", 130}, {"TERM", 143}, {"HUP", 129},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			t.Setenv("STAGE", tc.stage)
			var out, stderr bytes.Buffer
			code := run(strings.Fields("cp -t lab web2:/file ."), &out, &stderr)
			if code != tc.want || (out.Len() == 0) != (tc.stage == "probe") {
				t.Errorf("exit %d, stdout %q stderr %q", code, out.String(), stderr.String())
			}
			entries, err := os.ReadDir(paths.RuntimeDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "ssh-config-") || strings.HasPrefix(e.Name(), "askpass-") {
					t.Errorf("left %s", e.Name())
				}
			}
		})
	}
}

func TestMatchedAddressVaultBindings(t *testing.T) {
	snapshotSetup(t, "#!/bin/sh\nexit 1\n")
	const master = "test master phrase"
	old := masterEnv
	masterEnv = master
	t.Cleanup(func() { masterEnv = old })
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gateway", Host: "192.0.2.1", Auth: "password"},
		{Name: "web", Host: "192.0.2.2", Auth: "password", Jump: "gateway"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPassword("lab", master, "gateway", "first"); err != nil {
		t.Fatal(err)
	}
	plan, err := prepareRun(t.Context(), "lab", "", app.Selection{}, []string{"192.0.2.2", "--", "true"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	need, err := plan.setupSessions(false)
	if err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host, f.Hosts[1].Host = "203.0.113.1", "203.0.113.2"
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPassword("lab", master, "web", "second"); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := plan.loadPasswords(t.Context(), "lab", need, runDiagnostics{Writer: &stderr}); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if len(plan.passwords) != 1 || plan.passwords["gateway"] != "first" {
		t.Fatal("expected only the original gateway password")
	}
}
