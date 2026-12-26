package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func runModes(t *testing.T, check func(*testing.T, string, string)) {
	t.Helper()
	for _, target := range []string{"web1", "-g web"} {
		for _, mode := range []string{"", "--json", "--ndjson", "--diff", "--tail 1", "--summary", "--only-failed"} {
			if mode == "--diff" && target == "web1" {
				continue
			}
			name := mode
			if name == "" {
				name = "text"
			}
			t.Run(target+"/"+name, func(t *testing.T) { check(t, mode, target) })
		}
	}
}

func TestRunPrepareExits(t *testing.T) {
	snapshotSetup(t, "#!/bin/sh\necho called >> \"$HOME/calls\"\n")
	runScriptInput(t)
	old := masterEnv
	masterEnv = ""
	t.Cleanup(func() { masterEnv = old })
	f := config.HostsFile{
		Hosts: []config.Host{
			{Name: "db1", Host: "192.0.2.1", Auth: "password", Groups: []string{"web"}},
			{Name: "web1", Host: "192.0.2.2", Auth: "password", Groups: []string{"web"}},
		},
		Policy: &config.Policy{Hosts: map[string]config.Rule{"web1": {Mode: "deny"}}},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if out := checkRunSub(t, "-t lab db1 -- x", 2, "sx: db1: master password needed: set SX_MASTER or use a terminal\n"); out != "" {
		t.Errorf("stdout %q", out)
	}
	runModes(t, func(t *testing.T, mode, target string) {
		for _, tc := range []struct {
			args          string
			exit          int
			message, kind string
		}{
			{"-t missing -P 0", 64, "sx run: -P needs a number from 1\n" + synopsis(runUsage), ""},
			{"-t missing", 2, `tenant "missing" not found`, "tenant_not_found"},
			{"-t lab", 3, "web1: denied by policy: web1 deny", "policy_denied"},
		} {
			want := tc.message
			if tc.kind != "" {
				want = "sx: " + tc.message + "\n"
				if mode == "--json" || mode == "--ndjson" {
					want = fmt.Sprintf(`{"exit":%d,"error":%q,"error_kind":%q,"stage":"prepare"}`+"\n", tc.exit, tc.message, tc.kind)
				}
			}
			args := tc.args + " " + mode + " " + target + " -- x"
			if out := checkRunSub(t, args, tc.exit, want); out != "" {
				t.Errorf("%s: stdout %q", args, out)
			}
		}
	})
	if _, err := os.Stat(filepath.Join(paths.Home(), "calls")); !os.IsNotExist(err) {
		t.Fatalf("unexpected ssh probe or command: %v", err)
	}
}

func runRows(t *testing.T, mode, out string) []runResult {
	t.Helper()
	var rows []runResult
	if mode == "--json" {
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatal(err, out)
		}
	} else {
		for line := range strings.Lines(out) {
			var r runResult
			if err := json.Unmarshal([]byte(line), &r); err != nil || !strings.HasSuffix(line, "\n") {
				t.Fatalf("invalid NDJSON line %q: %v", line, err)
			}
			rows = append(rows, r)
		}
	}
	return rows
}

func TestRunRemoteExits(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for arg in "$@"; do
	[ "$arg" != lab.web2 ] || exit 0
done
echo result
exit "$arg"
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	runModes(t, func(t *testing.T, mode, target string) {
		for _, status := range []int{0, 1, 2, 3, 64, 124} {
			args := fmt.Sprintf("-t lab -P 1 %s %s -- %d", mode, target, status)
			code, n, failed := status, 1, 0
			want, diagnostic := "result\n", ""
			if status != 0 {
				failed = 1
			}
			if target == "-g web" {
				code, n = failed, 2
				want = "web1 | result\n"
				if failed != 0 && (mode == "" || mode == "--only-failed" || mode == "--tail 1") {
					diagnostic = fmt.Sprintf("sx: 1 of 2 hosts failed: web1 (exit %d)\n", status)
				}
			}
			out := checkRunSub(t, args, code, diagnostic)
			switch mode {
			case "--json", "--ndjson":
				rows := runRows(t, mode, out)
				kind, stage := "", ""
				if failed != 0 {
					kind, stage = "remote_exit", "run"
				}
				if len(rows) != n || rows[0].Host != "web1" || rows[0].Exit != status || rows[0].TimedOut ||
					rows[0].ErrorKind != kind || rows[0].Stage != stage || rows[0].Stdout != "result\n" ||
					n == 2 && (rows[1].Host != "web2" || rows[1].Exit != 0) {
					t.Errorf("%s: %s", args, out)
				}
				continue
			case "--summary":
				want = fmt.Sprintf("%d total, %d succeeded, %d failed", n, n-failed, failed)
				if failed != 0 {
					want += ": web1"
				}
				want += "\n"
			case "--diff":
				want = fmt.Sprintf("1 host [web1] exit=%d\n  stdout: result\n1 host [web2] exit=0\n", status)
			case "--only-failed":
				if status == 0 {
					want = ""
				}
			}
			if out != want {
				t.Errorf("%s: stdout %q, want %q", args, out, want)
			}
		}
	})
}

func TestRunStops(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
echo started >> "$SX_TEST_STARTED"
kill -TERM "$PPID"
exec sleep 30
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	for _, stop := range []string{"timeout", "signal"} {
		t.Run(stop, func(t *testing.T) {
			runModes(t, func(t *testing.T, mode, target string) {
				file := filepath.Join(t.TempDir(), "started")
				t.Setenv("SX_TEST_STARTED", file)
				checkRunStop(t, mode, target, stop == "timeout")
				data, err := os.ReadFile(file)
				if stop == "timeout" && !os.IsNotExist(err) {
					t.Errorf("ssh started after deadline: %q, %v", data, err)
				}
				if stop == "signal" && (err != nil || string(data) != "started\n") {
					t.Errorf("commands started: %q, %v", data, err)
				}
			})
		})
	}
}

func checkRunStop(t *testing.T, mode, target string, timeout bool) {
	t.Helper()
	flags, exit, kind, msg := "", 143, "interrupted", "interrupted"
	second, summary := "not run: interrupted", "web1 (exit 143), web2 (not run)"
	if timeout {
		flags, exit, kind, msg = "-T 1ns", 124, "timeout", "timed out after 1ns"
		second, summary = msg, "web1 (timed out), web2 (timed out)"
	}
	group := target == "-g web"
	code, diagnostic, want := exit, "sx: "+msg+"\n", ""
	if group {
		code = 1
		diagnostic = "web1 | sx: " + msg + "\nweb2 | sx: " + second + "\nsx: 2 of 2 hosts failed: " + summary + "\n"
	} else if mode == "" && timeout {
		diagnostic = "sx: web1: " + msg + "\n"
	}
	switch mode {
	case "--json", "--ndjson":
		diagnostic = ""
	case "--summary":
		diagnostic, want = "", "1 total, 0 succeeded, 1 failed: web1\n"
		if group {
			want = "2 total, 0 succeeded, 2 failed: web1, web2\n"
			if !timeout {
				want = "2 total, 0 succeeded, 2 failed: web1, web2 (not run)\n"
			}
		}
	case "--diff":
		diagnostic, want = "", "2 hosts [web1, web2] exit=124 error=timed out after 1ns\n"
		if !timeout {
			want = "1 host [web1] exit=143 error=interrupted\n1 host [web2] exit=2 error=not run: interrupted\n"
		}
	}
	out := checkRunSub(t, "-t lab -P 1 "+flags+" "+mode+" "+target+" -- x", code, diagnostic)
	if mode != "--json" && mode != "--ndjson" {
		if out != want {
			t.Errorf("stdout %q, want %q", out, want)
		}
		return
	}
	rows := runRows(t, mode, out)
	if group && len(rows) != 2 || !group && len(rows) != 1 {
		t.Fatal(out)
	}
	for i, row := range rows {
		if i == 1 && !timeout {
			exit, kind, msg = 2, "not_run", second
		}
		if row.Host != fmt.Sprintf("web%d", i+1) || row.Exit != exit || row.ErrorKind != kind ||
			row.Error != msg || row.TimedOut != timeout || row.Stage != "run" || row.Stdout != "" || row.Stderr != "" {
			t.Errorf("unexpected result %s", out)
		}
	}
}

func TestRunPipeExits(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for arg in "$@"; do
	case "$arg" in
		lab.web1) echo web1 >> "$SX_TEST_STARTED"; printf result; exit 3 ;;
		lab.web2) echo web2 >> "$SX_TEST_STARTED"; exit 0 ;;
	esac
done
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	t.Setenv("PATH", paths.Home()+":"+os.Getenv("PATH"))
	runModes(t, func(t *testing.T, mode, target string) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		defer w.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunClosedPipe$")
		args := "run -t lab -P 1 " + mode + " " + target + " -- x"
		file := filepath.Join(t.TempDir(), "started")
		cmd.Env = append(os.Environ(), "SX_TEST_PIPE_ARGS="+args, "SX_TEST_STARTED="+file, "GORACE=atexit_sleep_ms=0")
		var stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = w, &stderr
		want, started := "sx: broken pipe\n", "web1\n"
		if target == "-g web" {
			switch mode {
			case "--summary", "--diff", "--json":
				started += "web2\n"
			case "", "--tail 1", "--only-failed":
				if mode == "" {
					want = "web2 | sx: not run: interrupted\n" + want
				}
				want += "sx: 2 of 2 hosts failed: web1 (exit 3), web2 (not run)\n"
			}
		}
		if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 || stderr.String() != want {
			t.Errorf("%s: %v, stderr %q, want exit 1 and %q", args, err, stderr.String(), want)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != started {
			t.Errorf("started %q, %v, want %q", data, err, started)
		}
	})
}
