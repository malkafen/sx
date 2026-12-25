package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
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
if [ "$STAGE" != copy ]; then echo started; exit 7; fi
sleep 10 &
child=$!
trap '' TERM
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
			t.Setenv("STAGE", tc.stage)
			var out, stderr bytes.Buffer
			code := run(strings.Fields("cp -t lab "+tc.flags+" web1:/file ."), &out, &stderr)
			if code != tc.code || out.String() != tc.out || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
			if left := snapshotFiles(t); len(left) != 0 {
				t.Errorf("snapshot left: %v", left)
			}
		})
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
		os.Exit(run(strings.Fields("cp -t lab -T 10 web1:/file ."), os.Stdout, os.Stderr))
	}
	setupCopy(t, "#!/bin/sh\nexit 0\n", "#!/bin/sh\necho ready\nexec sleep 30\n")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-ic", `
"$SX_TEST_BIN" -test.run=^TestCopySuspend$
[[ -n $(jobs -sp) ]] || exit 1
kill -CONT %1
kill -TERM %1
wait
`)
	cmd.Env = append(os.Environ(), "TERM=dumb", "SX_TEST_BIN="+os.Args[0], "SX_TEST_COPY_JOB=1",
		"PATH="+os.Getenv("HOME")+":"+os.Getenv("PATH"))
	tty, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	sc := bufio.NewScanner(tty)
	for sc.Scan() {
		if sc.Text() == "ready" {
			if _, err := tty.Write([]byte{0x1a}); err != nil {
				t.Error(err)
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Ctrl+Z did not stop the sx job: %v", err)
	}
}
