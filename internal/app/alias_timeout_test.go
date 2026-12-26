package app

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
)

func TestAliasWaitTimeout(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "via", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "192.0.2.1", Args: []string{"-J", "via", "--", "true"}})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(paths.ConfigRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	code, err := s.Run(ctx, nil, io.Discard, io.Discard, false)
	if code != runner.ExitTimeout || !errors.Is(err, runner.ErrTimeout) || time.Since(start) > 2*time.Second {
		t.Fatalf("exit %d after %v: %v", code, time.Since(start), err)
	}
}
