package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/runner"
)

func TestPipeCanceledGate(t *testing.T) {
	r, f, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer f.Close()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := pipeWriter{file: f, wait: ctx, gate: make(chan struct{}, 1)}
		w.gate <- struct{}{}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if n, err := w.Write([]byte("late")); n != 0 || err != runner.ErrOutputInterrupted {
				t.Errorf("busy gate: %d, %v", n, err)
			}
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("write returned before cancellation")
		default:
		}
		cancel()
		<-done
		if len(w.gate) != 1 {
			t.Fatal("canceled write released another writer's gate")
		}
		<-w.gate
		if wait, final := w.pollWait(); wait != 0 || !final {
			t.Fatalf("poll after cancellation: %v, final %v", wait, final)
		}
		if n, err := w.Write([]byte("ok")); n != 2 || err != nil || len(w.gate) != 0 {
			t.Fatalf("ready pipe: %d, %v, gate %d", n, err, len(w.gate))
		}
	})
	checkPipeBytes(t, r, f, []byte("ok"))
}

func TestPipeCanceledWrite(t *testing.T) {
	r, f, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer f.Close()
	fd := int(f.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	size, err := unix.FcntlInt(uintptr(fd), unix.F_GETPIPE_SZ, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := pipeWriter{wait: ctx}
	if n, err := w.write(fd, []byte("late"), true); n != 0 || err != runner.ErrOutputInterrupted {
		t.Fatalf("stopped writer: %d, %v", n, err)
	}
	pattern := []byte("output")
	data := bytes.Repeat(pattern, size/len(pattern)+1)
	timer := time.AfterFunc(2*time.Second, func() { r.Close() })
	n, err := w.write(fd, data, false)
	if !timer.Stop() {
		t.Fatal("write waited for space after cancellation")
	}
	if n <= 0 || n >= len(data) || err != runner.ErrOutputInterrupted {
		t.Fatalf("partial write: %d of %d, %v", n, len(data), err)
	}
	checkPipeFull(t, fd)
	checkPipeBytes(t, r, f, data[:n])
}

func checkPipeFull(t *testing.T, fd int) {
	t.Helper()
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	for {
		n, err := unix.Poll(fds, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n != 0 {
			t.Fatalf("pipe still writable: poll returned %d, %v", n, err)
		}
		return
	}
}

func checkPipeBytes(t *testing.T, r, f *os.File, want []byte) {
	t.Helper()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("pipe contents differ: read %d bytes, %v; want %d bytes", len(got), err, len(want))
	}
}
