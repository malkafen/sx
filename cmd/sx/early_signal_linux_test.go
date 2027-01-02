package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestEarlySignal(t *testing.T) {
	if args := os.Getenv("SX_EARLY_ARGS"); args != "" {
		masterEnv = os.Getenv(MasterEnv)
		os.Unsetenv(MasterEnv)
		os.Exit(run(strings.Fields(args), os.Stdout, os.Stderr))
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "PATH"} {
		t.Setenv(name, dir)
	}
	for _, name := range []string{"ssh", "scp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho started >> \"$HOME/started\"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "a", Host: "192.0.2.1", Groups: []string{"web"}, Auth: "password"},
		{Name: "b", Host: "192.0.2.2", Groups: []string{"web"}},
	}}
	if err := config.SaveHosts("global", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Create(filepath.Join(paths.RuntimeDir(), "scrypt.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		wait, args string
		sig        syscall.Signal
	}{
		{"script", "run --json --script - -g web", syscall.SIGTERM},
		{"script", "run --ndjson --script - a", syscall.SIGHUP},
		{"script", "run --json --script - missing", syscall.SIGINT},
		{"lock", "run --json a -- true", syscall.SIGINT},
		{"lock", "run --ndjson -g web -- true", syscall.SIGTERM},
		{"lock", "run -g web -- true", syscall.SIGHUP},
		{"lock", "run a -- true", syscall.SIGTERM},
		{"lock", "a -- true", syscall.SIGHUP},
		{"lock", "cp file a:path", syscall.SIGINT},
		{"lock", "cp --json file a:path", syscall.SIGTERM},
		{"lock", "cp --hosts a,b ssh target", syscall.SIGTERM},
		{"prompt", "run --json a -- true", syscall.SIGINT},
		{"prompt", "a -- true", syscall.SIGTERM},
		{"prompt", "cp file a:path", syscall.SIGHUP},
		{"prompt", "cp --json file a:path", syscall.SIGINT},
		{"prompt", "cp --hosts a,b ssh target", syscall.SIGINT},
		{"paused-before-prompt", "cp file a:path", syscall.SIGTERM},
		{"paused-at-prompt", "run a -- true", syscall.SIGTERM},
	} {
		t.Run(tc.wait+"/"+tc.args, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEarlySignal$")
			var out, stderr bytes.Buffer
			cmd.Dir = dir
			cmd.Stdout, cmd.Stderr = &out, &stderr
			ready, ptmx := earlySignalInput(t, cmd, tc.wait, lock.Name())
			cmd.Env = append(os.Environ(), "SX_EARLY_ARGS="+tc.args)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			for !ready() {
				if ctx.Err() != nil {
					t.Fatal("did not reach", tc.wait)
				}
				time.Sleep(time.Millisecond)
			}
			var err error
			if ptmx != nil && tc.sig == syscall.SIGINT {
				_, err = ptmx.WriteString("\x03")
			} else {
				err = cmd.Process.Signal(tc.sig)
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if ptmx != nil && ready() {
				t.Error("terminal echo still disabled")
			}
			if _, err := os.Stat(filepath.Join(dir, "started")); !os.IsNotExist(err) {
				t.Fatal("ssh or scp started")
			}
			checkEarlyResult(t, tc.args, cmd.ProcessState, &out, &stderr)
		})
	}
}

// Signal only after sx has consumed a byte, opened the held lock or disabled echo.
func earlySignalInput(t *testing.T, cmd *exec.Cmd, wait, lock string) (ready func() bool, ptmx *os.File) {
	t.Helper()
	t.Setenv(MasterEnv, "")
	switch wait {
	case "script":
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			r.Close()
			w.Close()
		})
		cmd.Stdin = r
		if _, err := w.WriteString("x"); err != nil {
			t.Fatal(err)
		}
		ready = func() bool {
			n, err := unix.IoctlGetInt(int(r.Fd()), unix.TIOCINQ)
			return err == nil && n == 0
		}
	case "lock":
		t.Setenv(MasterEnv, "test master phrase")
		fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { unix.Close(fd) })
		if _, err := unix.InotifyAddWatch(fd, lock, unix.IN_OPEN); err != nil {
			t.Fatal(err)
		}
		ready = func() bool {
			var buf [unix.SizeofInotifyEvent]byte
			n, _ := unix.Read(fd, buf[:])
			return n > 0
		}
	case "prompt", "paused-before-prompt", "paused-at-prompt":
		m, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			m.Close()
			tty.Close()
		})
		pause := func() {
			if err := unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOOFF); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON) })
		}
		if wait == "paused-before-prompt" {
			pause()
		}
		ptmx = m
		cmd.Stdin = tty
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		ready = func() bool {
			st, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
			if err != nil {
				t.Fatal(err)
			}
			if st.Lflag&unix.ECHO != 0 {
				return false
			}
			if wait == "paused-at-prompt" {
				n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCINQ)
				if err != nil {
					t.Fatal(err)
				}
				if n == 0 {
					return false
				}
				pause()
			}
			return true
		}
	}

	return ready, ptmx
}

func checkEarlySignal(t *testing.T, args string, state *os.ProcessState, out, stderr *bytes.Buffer) {
	t.Helper()
	want, hosts := 2, []string{"a"}
	if strings.Contains(args, "-g web") {
		want, hosts = 1, []string{"a", "b"}
	}
	if state.ExitCode() != want {
		t.Fatalf("%v, want exit %d, stdout %q, stderr %q", state, want, out.String(), stderr.String())
	}
	if strings.Contains(args, "missing") {
		var r runResult
		if out.Len() != 0 || json.Unmarshal(stderr.Bytes(), &r) != nil || r.Stage != "prepare" || r.ErrorKind != "host_not_found" {
			t.Fatalf("stdout %q, stderr %q", out.String(), stderr.String())
		}
		return
	}
	var rows []runResult
	switch {
	case strings.Contains(args, "--json"):
		if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
			t.Fatal(err, out.String())
		}
	case strings.Contains(args, "--ndjson"):
		for line := range strings.Lines(out.String()) {
			var r runResult
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				t.Fatal(err, line)
			}
			rows = append(rows, r)
		}
	default:
		if out.Len() != 0 || !strings.Contains(stderr.String(), "not run: interrupted") ||
			want == 1 && !strings.Contains(stderr.String(), "a (not run), b (not run)") {
			t.Fatalf("stdout %q, stderr %q", out.String(), stderr.String())
		}
		return
	}
	var got []string
	for _, r := range rows {
		if r.Exit != 2 || r.ErrorKind != "not_run" || r.Stage != "run" {
			t.Errorf("unexpected result %+v", r)
		}
		got = append(got, r.Host)
	}
	slices.Sort(got)
	if !slices.Equal(got, hosts) || stderr.Len() != 0 {
		t.Fatalf("hosts %v, stderr %q", got, stderr.String())
	}
}

func checkEarlyResult(t *testing.T, args string, state *os.ProcessState, out, stderr *bytes.Buffer) {
	t.Helper()
	if !strings.HasPrefix(args, "cp --json ") {
		checkEarlySignal(t, args, state, out, stderr)
		return
	}
	var report copyReport
	if state.ExitCode() != 2 || stderr.Len() != 0 || json.Unmarshal(out.Bytes(), &report) != nil || len(report.Hosts) != 1 {
		t.Fatalf("%v, stdout %q, stderr %q", state, out.String(), stderr.String())
	}
	want := copyStatus{Status: "failed", Exit: 2, ErrorKind: "interrupted"}
	host := report.Hosts[0]
	if report.copyStatus != want || host.copyStatus != want || host.Host != "a" || host.Stage != "prepare" {
		t.Fatalf("unexpected result %s", out.String())
	}
}
