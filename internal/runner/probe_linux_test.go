package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestCancelSSHProbeChildren(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "ssh")
	if err := os.WriteFile(stub, []byte(`#!/bin/sh
sleep 20 &
echo $! > "$PROBE_CHILD"
wait
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for _, mode := range []string{"probe", "credentials", "terminal"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "terminal" {
				master, tty, err := pty.Open()
				if err != nil {
					t.Fatal(err)
				}
				defer master.Close()
				defer tty.Close()
				old := os.Stdin
				os.Stdin = tty
				defer func() { os.Stdin = old }()
			}
			marker := filepath.Join(dir, mode)
			t.Setenv("PROBE_CHILD", marker)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				if mode == "probe" {
					ProbeG(ctx, stub, nil)
				} else {
					effective(ctx, nil, "web1")
				}
			}()
			var pid int
			for limit := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(5 * time.Millisecond) {
				b, _ := os.ReadFile(marker)
				pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
				if time.Now().After(limit) {
					t.Fatal("probe child did not start")
				}
			}
			if mode == "terminal" {
				if g, err := syscall.Getpgid(pid); err != nil || g != syscall.Getpgrp() {
					t.Errorf("terminal child group %d differs from shell job: %v", g, err)
				}
			}
			cancel()
			<-done
			for limit := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
				b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
				if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) || strings.Contains(string(b), ") Z ") {
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if time.Now().After(limit) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("probe child survived cancellation")
				}
			}
		})
	}
}
