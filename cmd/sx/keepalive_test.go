package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/app"
)

func TestCommandKeepalives(t *testing.T) {
	const stub = `#!/bin/sh
if [ "$1" = -G ]; then
	[ "$INTERVAL" != fail ] || exit 1
	echo "connecttimeout $CONNECT"
	case " $* " in
		*" -o ServerAliveInterval=25 "*) echo "serveraliveinterval 25" ;;
		*) echo "serveraliveinterval $INTERVAL" ;;
	esac
	exit 0
fi
echo "$*"
`
	setupCopy(t, stub, stub)
	for _, tc := range []struct {
		interval, connect      string
		wantAlive, wantConnect bool
	}{
		{"0", "none", true, true},
		{"0", "30", true, false},
		{"45", "none", false, true},
		{"fail", "none", false, false},
	} {
		t.Setenv("INTERVAL", tc.interval)
		t.Setenv("CONNECT", tc.connect)
		for _, cmd := range []struct {
			args      string
			wantAlive bool
		}{
			{"run -t lab web1 -- uptime", tc.wantAlive},
			{"-t lab web1 -- uptime", tc.wantAlive},
			{"cp -t lab web1:/file .", tc.wantAlive},
			{"run -t lab web1 -o ServerAliveInterval=25 -- uptime", false},
		} {
			var out, stderr bytes.Buffer
			code := run(strings.Fields(cmd.args), &out, &stderr)
			got := out.String()
			if code != 0 || got == "" || strings.Contains(got, "-o ServerAliveInterval=10 ") != cmd.wantAlive ||
				strings.Contains(got, "-o ConnectTimeout=15 ") != tc.wantConnect {
				t.Errorf("sx %s with %+v: exit %d, args %q, stderr %q", cmd.args, tc, code, got, stderr.String())
			}
		}
	}
}

func TestCopyTimeout(t *testing.T) {
	setupCopy(t, `#!/bin/sh
if [ "$STAGE" = probe ]; then exec sleep 30; fi
`, `#!/bin/sh
if [ "$STAGE" = warmup ]; then exit 0; fi
if [ "$STAGE" != copy ]; then echo started; exit 7; fi
sleep 10 &
child=$!
trap '' TERM
echo "$child" > "$HOME/child"
wait "$child" 2>/dev/null
echo "child $?"
`)
	for _, tc := range []struct {
		stage, flags    string
		code            int
		out, diagnostic string
	}{
		{"probe", "--timeout=250ms", 124, "", "sx: web1: timed out after 250ms\n"},
		{"copy", "-T 1", 124, "child 143\n", "sx: web1: timed out after 1s\n"},
		{"done", "--timeout 5m", 7, "started\n", ""},
		{"invalid", "-T 0", exitUsage, "", "bad value"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			if tc.stage == "copy" {
				warmCopyStubs(t)
			}
			t.Setenv("STAGE", tc.stage)
			var out, stderr bytes.Buffer
			code := run(strings.Fields("cp -t lab "+tc.flags+" web1:/file ."), &out, &stderr)
			if code != tc.code || out.String() != tc.out || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
			if tc.stage == "copy" {
				checkCopyChild(t)
			}
			if left := snapshotFiles(t); len(left) != 0 {
				t.Errorf("snapshot left: %v", left)
			}
		})
	}
}

// macOS can spend the whole copy deadline on first launch of a new executable.
func warmCopyStubs(t *testing.T) {
	t.Helper()
	for _, prog := range []string{app.SSHProg, app.SCPProg} {
		cmd := exec.CommandContext(t.Context(), prog)
		cmd.Env = append(os.Environ(), "STAGE=warmup")
		if err := cmd.Run(); err != nil {
			t.Fatalf("warm up %s: %v", prog, err)
		}
	}
}

func checkCopyChild(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "child"))
	if err != nil {
		t.Errorf("scp did not reach wait: %v", err)
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 || syscall.Kill(pid, 0) != syscall.ESRCH {
		t.Errorf("expected reaped scp child, got PID %q", b)
	}
}

func TestCopyFullPipe(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", "#!/bin/sh\necho last >&2\n")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fillPipe(t, w)
	guard := time.AfterFunc(12*time.Second, func() { r.Close() })
	code := run(strings.Fields("cp -t lab -T 1 web1:/file ."), w, w)
	if !guard.Stop() {
		t.Fatal("copy stuck on unread pipe")
	}
	if code != 124 {
		t.Fatalf("unread pipe: exit %d, want 124", code)
	}
}

func TestCopySuspend(t *testing.T) {
	if os.Getenv("SX_TEST_COPY_JOB") == "1" {
		fmt.Println(os.Getpid())
		os.Exit(run(strings.Fields("cp -t lab -T 10 web1:/file ."), os.Stdout, os.Stderr))
	}
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
echo "$$"
echo ready
read -r line </dev/tty && [ "$line" = resume ] || exit 1
exit 42
`)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-ic", `
"$SX_TEST_BIN" -test.run=^TestCopySuspend$
[[ $? == $((128 + $(kill -l TSTP))) ]] || exit 1
echo stopped
fg %1
[[ $? == 42 ]]
`)
	cmd.Env = append(os.Environ(), "TERM=dumb", "SX_TEST_BIN="+os.Args[0], "SX_TEST_COPY_JOB=1",
		"PATH="+os.Getenv("HOME")+":"+os.Getenv("PATH"))
	// A stopped job can retain the PTY slave after Bash exits.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	deadline, _ := ctx.Deadline()
	if err := r.SetReadDeadline(deadline); err != nil {
		w.Close()
		t.Fatal(err)
	}
	cmd.Stdout = w
	tty, err := pty.Start(cmd)
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	// Darwin can wait for pending terminal output before changing job control.
	go io.Copy(io.Discard, tty)
	checkCopyJob(t, cmd, tty, r)
}

func checkCopyJob(t *testing.T, cmd *exec.Cmd, tty, events *os.File) {
	t.Helper()
	var jobs []int
	sc := bufio.NewScanner(events)
	for sc.Scan() {
		switch sc.Text() {
		case "ready":
			if _, err := tty.Write([]byte{0x1a}); err != nil {
				t.Error(err)
			}
		case "stopped":
			if _, err := tty.WriteString("resume\n"); err != nil {
				t.Error(err)
			}
		default:
			if pid, err := strconv.Atoi(sc.Text()); err == nil {
				jobs = append(jobs, pid)
			}
		}
	}
	for _, pid := range jobs {
		stopCopyJob(t, cmd.Process.Pid, pid)
	}
	if err := sc.Err(); err != nil {
		t.Errorf("copy job: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Ctrl+Z and fg did not stop and resume the sx job: %v", err)
	}
}

func stopCopyJob(t *testing.T, session, pid int) {
	if pid <= 1 {
		return
	}
	t.Helper()
	group, err := unix.Getpgid(pid)
	if err != nil || group <= 1 {
		return
	}
	if sid, err := unix.Getsid(pid); err != nil || sid != session {
		return
	}
	if err := unix.Kill(-group, unix.SIGKILL); err != nil && err != unix.ESRCH {
		t.Errorf("kill copy job: %v", err)
	}
}
