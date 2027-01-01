package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestJumpCleanup(t *testing.T) {
	const stub = `#!/bin/sh
[ "$1" != -G ] || exit 0
sx=$PPID
trap 'echo INT; exit 130' INT
(
	(
		trap '' INT TERM HUP
		exec 3<>"$HOME/alive"
		echo ready
		if [ -n "$SIGNAL" ]; then kill -"$SIGNAL" "$sx"; fi
		read line <&3
	) &
	wait
) &
wait
`
	for _, tc := range []struct {
		args, signal string
		exit         int
	}{
		{"run -t lab -T 1 web2 -- uptime", "", 124},
		{"run -t lab web2 -- uptime", "INT", 130},
		{"run -t lab --hosts web2 -- uptime", "HUP", 1},
		{"cp -t lab web2:/file .", "TERM", 143},
	} {
		t.Run(tc.args, func(t *testing.T) {
			setupCopy(t, stub, stub)
			t.Setenv("SIGNAL", tc.signal)
			path := filepath.Join(os.Getenv("HOME"), "alive")
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			code := run(strings.Fields(tc.args), &out, &stderr)
			if code != tc.exit || !strings.Contains(out.String(), "ready") {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
			if tc.signal == "INT" && out.String() != "ready\nINT\n" {
				t.Errorf("expected forwarded SIGINT, stdout %q", out.String())
			}
			// The last reader closes on exit, even if init hasn't reaped it.
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
				if errors.Is(err, syscall.ENXIO) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if time.Now().After(deadline) {
					f.WriteString("done\n")
					f.Close()
					t.Fatal("jump still alive")
				}
				f.Close()
			}
		})
	}
}

func TestBackgroundTerminalRead(t *testing.T) {
	if os.Getenv("SX_TEST_BACKGROUND_JOB") == "1" {
		os.Exit(run(strings.Fields("run -t lab -T 10 web1 -- uptime"), os.Stdout, os.Stderr))
	}
	snapshotSetup(t, `#!/bin/sh
[ "$1" != -G ] || exit 0
read -r line && [ "$line" = resume ]
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-ic", `
"$SX_TEST_BIN" -test.run=^TestBackgroundTerminalRead$ &
wait "$!"
[[ $? == $((128 + $(kill -l TTIN))) ]] || exit 1
fg
`)
	cmd.Env = append(os.Environ(), "TERM=dumb", "SX_TEST_BIN="+os.Args[0], "SX_TEST_BACKGROUND_JOB=1",
		"PATH="+os.Getenv("HOME")+":"+os.Getenv("PATH"))
	tty, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if _, err := tty.WriteString("resume\n"); err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(tty)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("expected SIGTTIN followed by a successful fg: %v\n%s", err, out)
	}
}
