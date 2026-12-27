package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func TestRenameWithoutVaultDuringTenantRemoval(t *testing.T) {
	setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	h := config.Host{Name: "alpha", Host: "192.0.2.1"}
	must(AddHost("lab", h))
	next := h
	next.Name = "delta"
	must(os.MkdirAll(paths.TenantState("lab"), 0o700))
	path := paths.HistoryFile("lab")
	must(unix.Mkfifo(path, 0o600))
	lock, err := os.Open(filepath.Join(paths.ConfigRoot(), ".lock"))
	must(err)
	defer lock.Close()

	done := make(chan error, 1)
	go func() { done <- UpdateHost("lab", h, next) }()
	// The reader cannot finish the history rewrite until it gets EOF.
	w := waitForHistoryReader(t, path, done)
	defer w.Close()
	_, err = w.WriteString("{\"host\":\"alpha\",\"op\":\"ssh\"}\n")
	must(err)
	err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		must(lock.Close())
		must(RemoveTenant("lab"))
		t.Error("tenant removal finished while the rename was reading history")
	} else if !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatal(err)
	}
	must(w.Close())
	must(<-done)
	if !TenantExists("lab") {
		t.Fatalf("tenant missing after rename, remaining history: %+v", history.Read("lab"))
	}

	rows := history.Read("lab")
	if len(rows) != 1 || rows[0].Host != next.Name {
		t.Fatalf("renamed history: %+v", rows)
	}
	reused := config.Host{Name: "alpha", Host: "192.0.2.2"}
	must(AddHost("lab", reused))
	must(history.Append("lab", history.Record{Host: reused.Name, Op: "scp"}))
	must(RemoveHost("lab", next.Name))
	rows = history.Read("lab")
	if len(rows) != 1 || rows[0].Host != reused.Name || rows[0].Op != "scp" {
		t.Fatalf("reused name: %+v", rows)
	}
	must(RemoveTenant("lab"))
	if _, err := os.Stat(paths.TenantState("lab")); !os.IsNotExist(err) {
		t.Fatalf("deleted tenant state recreated with history: %+v", history.Read("lab"))
	}
}

func waitForHistoryReader(t *testing.T, path string, done <-chan error) *os.File {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		w, err := os.OpenFile(path, os.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			return w
		}
		if !errors.Is(err, unix.ENXIO) {
			t.Fatal(err)
		}
		select {
		case <-deadline.C:
			t.Fatal("rename did not start reading history")
		case err := <-done:
			t.Fatalf("rename ended before reading history: %v", err)
		default:
			runtime.Gosched()
		}
	}
}
