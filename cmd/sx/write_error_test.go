package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestTextOutputWriteError(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{
		{Name: "db1", Host: "192.0.2.1", Groups: []string{"all"}},
		{Name: "web1", Host: "192.0.2.2", Groups: []string{"all", "web"}},
	}}); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })

	for _, args := range []string{
		"-l -t lab",
		"-l --json -t lab",
		"run -t lab -g web -- x",
		"run -t lab -g web -M 4 -- x",
		"run -t lab -g web --json -- x",
	} {
		var stderr bytes.Buffer
		if code := run(strings.Fields(args), failingOutput{}, &stderr); code != 1 || strings.Count(stderr.String(), "sx: write failed\n") != 1 {
			t.Errorf("%s: exit %d, stderr %q", args, code, stderr.String())
		}
	}

	var out, stderr bytes.Buffer
	code := run(strings.Fields("run -t lab -g all -- x"), failingOutput{}, &stderr)
	for _, want := range []string{"db1  | warn lab.db1\n", "web1 | warn lab.web1\n", "sx: write failed\n", "sx: 1 of 2 hosts failed: db1 (exit 3)\n"} {
		if code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("exit %d, stderr %q lacks %q", code, stderr.String(), want)
		}
	}

	for _, group := range []string{"web", "all"} {
		out.Reset()
		if code := run([]string{"run", "-t", "lab", "-g", group, "--", "x"}, &out, failingOutput{}); code != 1 || !strings.Contains(out.String(), "web1 | no newline\n") {
			t.Errorf("failed stderr, group %s: exit %d, stdout %q", group, code, out.String())
		}
	}
}

func TestLineWriterKeepsError(t *testing.T) {
	w := &lineWriter{mu: &sync.Mutex{}, w: failingOutput{}}
	if n, err := w.Write([]byte("a\nb\n")); n != 4 || err != nil {
		t.Fatalf("wrote %d, %v", n, err)
	}
	if w.err == nil {
		t.Fatal("missing write error")
	}
}

func TestRunOutputWriteError(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
case "$arg" in
  partial) printf '\342' ;;
  large) dd if=/dev/zero bs=65536 count=64 2>/dev/null && echo finished >&2 ;;
  fail) printf X; exit 7 ;;
  -s) exec sh -s ;;
  *) printf X ;;
esac
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	for _, args := range []string{
		"run -t lab -M 1k web1 -- x",
		"run -t lab -M 1k web1 -- partial",
		"run -t lab -M 1k -T 60 web1 -- large",
		"run -t lab -M 1k web1 -- fail",
		"run -t lab -M 1k -g web -- x",
		"run -t lab -M 1k --script - web1",
		"run -t lab --only-failed web1 -- fail",
		"run -t lab --tail 1 web1 -- x",
		"run -t lab web1 -- x",
		"-t lab web1 -- x",
	} {
		t.Run(args, func(t *testing.T) {
			if strings.Contains(args, "--script") {
				in, err := os.CreateTemp(t.TempDir(), "script")
				if err != nil {
					t.Fatal(err)
				}
				defer in.Close()
				if _, err := in.WriteAt([]byte("printf X"), 0); err != nil {
					t.Fatal(err)
				}
				old := os.Stdin
				os.Stdin = in
				defer func() { os.Stdin = old }()
			}
			var stderr bytes.Buffer
			code := run(strings.Fields(args), failingOutput{}, &stderr)
			if code != 1 || strings.Count(stderr.String(), "sx: write failed\n") != 1 {
				t.Errorf("exit %d, stderr %q", code, stderr.String())
			}
			if strings.HasSuffix(args, "large") && !strings.Contains(stderr.String(), "finished\n") {
				t.Errorf("ssh did not finish, stderr %q", stderr.String())
			}
		})
	}
}

func TestRunRedirectedWriteError(t *testing.T) {
	snapshotSetup(t, fakeSSH)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	// A read-only file fails writes on both Linux and macOS.
	bad, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	for _, args := range []string{"run -t lab -M 1k", "run -t lab", "-t lab"} {
		cmd := strings.Fields(args + " web1 -- x")
		var stdout, stderr bytes.Buffer
		if code := run(cmd, bad, &stderr); code != 1 || strings.Count(stderr.String(), "sx: write ") != 1 {
			t.Errorf("%s stdout: exit %d, stderr %q", args, code, stderr.String())
		}
		if code := run(cmd, &stdout, bad); code != 1 || !strings.Contains(stdout.String(), "no newline") {
			t.Errorf("%s stderr: exit %d, stdout %q", args, code, stdout.String())
		}
		if code := run(cmd, bad, bad); code != 1 {
			t.Errorf("%s merged: exit %d", args, code)
		}
	}
}

func TestCopyOutputWriteError(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
dd if=/dev/zero bs=65536 count=64 >&2 2>/dev/null && echo finished
`)
	var stdout bytes.Buffer
	code := run(strings.Fields("cp -t lab web1:/file ."), &stdout, failingOutput{})
	if code != 1 || stdout.String() != "finished\n" {
		t.Fatalf("exit %d, stdout %q", code, stdout.String())
	}
}

func TestCapturedStderrAfterStdoutError(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo problem >&2
echo data
exit 3
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	for _, args := range []string{"--tail 5 web1", "--only-failed web1", "--tail 1 -g web -P 1", "--diff --hosts web1"} {
		var stderr bytes.Buffer
		code := run(strings.Fields("run -t lab "+args+" -- x"), failingOutput{}, &stderr)
		got := stderr.String()
		if code != 1 || strings.Count(got, "sx: write failed\n") != 1 || !strings.Contains(got, "problem\n") || strings.Contains(args, "-g") && !strings.Contains(got, "web2 | problem\n") {
			t.Errorf("%s: exit %d, stderr %q", args, code, got)
		}
	}
}

func TestDiffStderrAfterStdoutError(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
case "$*" in
  *lab.web2*) echo second >&2 ;;
  *) echo first >&2 ;;
esac
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	var stderr bytes.Buffer
	code := run(strings.Fields("run -t lab --diff -g web -- x"), failingOutput{}, &stderr)
	want := "  web1 stderr: first\n  web2 stderr: second\nsx: write failed\n"
	if code != 1 || stderr.String() != want {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}
