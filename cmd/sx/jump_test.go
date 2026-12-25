package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestJumpCleanup(t *testing.T) {
	const stub = `#!/bin/sh
[ "$1" != -G ] || exit 0
sx=$PPID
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
