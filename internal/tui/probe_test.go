package tui

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestShutdownPasswordProbe(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	const master = "test master phrase"
	if err := app.SetPassword("lab", master, "web1", "synthetic password"); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "pid")
	t.Setenv("PROBE_CHILD", marker)
	t.Setenv("PATH", filepath.Dir(app.SSHProg)+":"+os.Getenv("PATH"))
	if err := os.WriteFile(app.SSHProg, []byte("#!/bin/sh\necho $$ > \"$PROBE_CHILD\"\nexec sleep 12\n"), 0755); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.master = master
	cmd := m.connect(app.Request{Tenant: "lab", Target: "web1"})
	op := cmd().(tea.BatchMsg)[1]
	done := make(chan struct{})
	go func() { defer close(done); op() }()
	var pid int
	for limit := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(5 * time.Millisecond) {
		b, _ := os.ReadFile(marker)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		if time.Now().After(limit) {
			t.Fatal("probe did not start")
		}
	}
	m.shutdown()
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("shutdown left password probe alive")
	}
	<-done
}

func TestSignalDuringLoginProbe(t *testing.T) {
	if os.Getenv("SX_TEST_LOGIN_PROBE") == "1" {
		if err := Run(Options{Tenant: "lab", Target: "web1"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "pid")
	stub := "#!/bin/sh\necho $$ > \"$PROBE_CHILD\"\nexec sleep 15\n"
	if err := os.WriteFile(app.SSHProg, []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSignalDuringLoginProbe$")
	cmd.Env = append(os.Environ(), "SX_TEST_LOGIN_PROBE=1", "TERM=tmux-256color", "PROBE_CHILD="+marker, "PATH="+filepath.Dir(app.SSHProg)+":"+os.Getenv("PATH"))
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 20, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	go io.Copy(io.Discard, master)
	var pid int
	for pid == 0 && ctx.Err() == nil {
		b, _ := os.ReadFile(marker)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		time.Sleep(5 * time.Millisecond)
	}
	if pid == 0 {
		cmd.Wait()
		t.Fatal("login probe did not start")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Error(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("signal left login probe alive")
	}
}
