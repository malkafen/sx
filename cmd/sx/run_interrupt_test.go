package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestRunInterrupted(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	var f config.HostsFile
	for i := range 4 {
		f.Hosts = append(f.Hosts, config.Host{Name: fmt.Sprintf("web%d", i+1), Host: fmt.Sprintf("192.0.2.%d", i+1), Groups: []string{"web"}})
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = filepath.Join(dir, "ssh")
	t.Cleanup(func() { app.SSHProg = old })
	if err := os.WriteFile(app.SSHProg, []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
[ -z "$TEST_TRAP" ] || trap 'exit 0' INT TERM
echo started >> "$HOME/started"
[ -z "$TEST_TRAP" ] || while :; do sleep 0.05; done
exec sleep 30
`), 0755); err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(dir, "started")
	count := func() int {
		b, _ := os.ReadFile(started)
		return bytes.Count(b, []byte("\n"))
	}
	interrupt := func(t *testing.T, sig syscall.Signal, flags string, running int) (code int, stdout, stderr string) {
		t.Helper()
		os.Remove(started)
		var out, errOut bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- run(strings.Fields("run -t lab "+flags+" -- deploy"), &out, &errOut)
		}()
		for deadline := time.Now().Add(20 * time.Second); count() < running; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("ssh did not start")
			}
		}
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		select {
		case code = <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("sx did not stop")
		}
		if n := count(); n != running {
			t.Errorf("%d hosts started, want %d", n, running)
		}
		if left, _ := filepath.Glob(filepath.Join(paths.RuntimeDir(), "askpass-*")); len(left) != 0 {
			t.Errorf("askpass sockets left: %v", left)
		}
		return code, out.String(), errOut.String()
	}

	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		for _, parallel := range []int{1, 2} {
			for _, format := range []string{"--json", "--ndjson"} {
				t.Run(fmt.Sprintf("%s/P%d/%s", sig, parallel, format), func(t *testing.T) {
					code, out, stderr := interrupt(t, sig, fmt.Sprintf("%s -P %d -g web", format, parallel), parallel)
					if code != 1 || stderr != "" {
						t.Errorf("exit %d, stderr %q", code, stderr)
					}
					var rows []runResult
					if format == "--json" {
						if err := json.Unmarshal([]byte(out), &rows); err != nil {
							t.Fatal(err, out)
						}
					} else {
						for line := range strings.Lines(out) {
							var r runResult
							if err := json.Unmarshal([]byte(line), &r); err != nil {
								t.Fatal(err, out)
							}
							rows = append(rows, r)
						}
						slices.SortFunc(rows, func(a, b runResult) int { return strings.Compare(a.Host, b.Host) })
					}
					if len(rows) != 4 {
						t.Fatal(out)
					}
					stopped, notRun := 0, 0
					for _, r := range rows {
						switch {
						case r.Exit == 128+int(sig) && r.ErrorKind == "remote_exit":
							stopped++
						case r.Exit == exitNotRun && r.ErrorKind == errKindNotRun && r.Stage == "run" && r.Error != "":
							notRun++
						}
					}
					if stopped != parallel || notRun != 4-parallel {
						t.Errorf("%d stopped, %d not run: %s", stopped, notRun, out)
					}
				})
			}
		}
	}

	t.Run("text", func(t *testing.T) {
		code, _, stderr := interrupt(t, syscall.SIGHUP, "-P 1 --hosts web1,web2", 1)
		if code != 1 || !strings.Contains(stderr, "sx: 2 of 2 hosts failed: web1 (exit 129), web2 (not run)\n") {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("summary", func(t *testing.T) {
		_, out, _ := interrupt(t, syscall.SIGINT, "-P 1 --summary --hosts web1,web2", 1)
		if out != "2 total, 0 succeeded, 2 failed: web1, web2 (not run)\n" {
			t.Error(out)
		}
		_, out, _ = interrupt(t, syscall.SIGINT, "-P 1 --summary --json --hosts web1,web2", 1)
		if !strings.Contains(out, `"failed_hosts":["web1","web2"],"not_run_hosts":["web2"]`) {
			t.Error(out)
		}
	})
	t.Run("one host", func(t *testing.T) {
		if code, _, stderr := interrupt(t, syscall.SIGTERM, "web1", 1); code != 143 {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
	})
	t.Run("exit 0 after the signal", func(t *testing.T) {
		t.Setenv("TEST_TRAP", "1")
		code, _, stderr := interrupt(t, syscall.SIGINT, "--hosts web1", 1)
		if code != 1 || stderr != "sx: interrupted\n" {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
	})
}
