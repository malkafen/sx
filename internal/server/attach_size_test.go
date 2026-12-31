package server

import (
	"bytes"
	"os/exec"
	"testing"

	"github.com/creack/pty"
)

type sizeControl struct {
	bytes.Buffer
	onAttach func()
}

func (c *sizeControl) WriteString(line string) (int, error) {
	c.onAttach()
	return c.Buffer.WriteString(line)
}

func TestOrderedAttachSize(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctl := &sizeControl{}
	s := &server{pty: master, cmd: &exec.Cmd{}, ordered: true, ctl: ctl, first: make(chan struct{})}
	s.resize(24, 80, false)
	ctl.onAttach = func() {
		if !s.mu.TryLock() {
			t.Fatal("output lock held during attachment notification")
		}
		s.mu.Unlock()
		if rows, cols, err := pty.Getsize(tty); err != nil || rows != 36 || cols != 120 {
			t.Fatalf("size at attachment: %dx%d, error %v", cols, rows, err)
		}
	}
	if !s.attach(newFrameConn(nil), 36, 120, nil) || ctl.String() != "attached 1\n" {
		t.Fatal("missing attachment notification")
	}
}
