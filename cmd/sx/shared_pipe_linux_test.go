package main

import (
	"fmt"
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSharedPipeWriteAfterPoll(t *testing.T) {
	t.Run("blocking", func(t *testing.T) { sharedPipeWriteAfterPoll(t, false) })
	t.Run("nonblocking", func(t *testing.T) { sharedPipeWriteAfterPoll(t, true) })
}

func sharedPipeWriteAfterPoll(t *testing.T, nonblocking bool) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fd := int(w.Fd())
	if err := unix.SetNonblock(fd, nonblocking); err != nil {
		t.Fatal(err)
	}
	_, streams, stop := runContext(w, io.Discard)
	defer stop()
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || (flags&unix.O_NONBLOCK != 0) != nonblocking {
		t.Fatalf("caller's initial flags %#x, %v", flags, err)
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	if n, err := unix.Poll(fds, 0); err != nil || n != 1 {
		t.Fatalf("poll: %d, %v", n, err)
	}
	// A competing writer restores blocking mode on the shared descriptor.
	fillPipe(t, w)
	writer := streams.stdout.(*pipeWriter)
	if writer.guarded {
		check, err := os.OpenFile(fmt.Sprintf("/proc/self/fd/%d", fd), os.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			check.Close()
			t.Fatal("using a blocking descriptor despite accessible procfs")
		}
		writer.stopWaiting()
		if _, err := writer.Write([]byte("x")); err == nil {
			t.Error("write to a full pipe succeeded")
		}
		return
	}
	rc, err := writer.file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	if err := rc.Control(func(p uintptr) {
		flags, err := unix.FcntlInt(p, unix.F_GETFL, 0)
		if err != nil || flags&unix.O_NONBLOCK == 0 {
			t.Errorf("blocking write after poll, flags %#x, %v", flags, err)
			return
		}
		if _, err := unix.Write(int(p), []byte("x")); err != unix.EAGAIN {
			t.Errorf("full pipe write: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || flags&unix.O_NONBLOCK != 0 {
		t.Errorf("caller's flags %#x, %v", flags, err)
	}
}

func TestPipeCallerFlags(t *testing.T) {
	for _, nonblocking := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		defer w.Close()
		fd := w.Fd()
		if err := unix.SetNonblock(int(fd), nonblocking); err != nil {
			t.Fatal(err)
		}
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, streams, stop := runContext(w, w)
		if streams.stdout != streams.stderr {
			t.Error("merged pipe has separate writers")
		}
		_, err = streams.stdout.Write([]byte("x"))
		stop()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := unix.FcntlInt(fd, unix.F_GETFL, 0); err != nil || got != flags {
			t.Errorf("flags after output = %#x, %v; want %#x", got, err, flags)
		}
	}
}
