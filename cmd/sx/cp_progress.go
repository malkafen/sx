package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

func (c *copyCommand) copyStreams(h *hostOutput) (io.Writer, io.Writer) {
	if !c.progress {
		return h.streams(0)
	}
	// Keep the native scp meter off even on a terminal.
	out, errOut := h.streams(1)
	c.progressOut = errOut
	if c.asJSON {
		return out, io.Discard
	}
	return out, errOut
}

type copyCounter struct{ atomic.Int64 }

func (c *copyCounter) Write(p []byte) (int, error) {
	c.Add(int64(len(p)))
	return len(p), nil
}

func (j copyJob) startProgress(file string) func() {
	if !j.progress {
		return func() {}
	}
	counter := new(copyCounter)
	if j.options.Upload != nil {
		j.options.Upload.Progress = counter
	}
	last := int64(-1)
	update := func() {
		n := counter.Load()
		if file != "" {
			if info, err := os.Stat(file); err == nil {
				n = info.Size()
			}
		}
		if n > last {
			fmt.Fprintf(j.progressOut, "%s: %d bytes\n", j.session.Label(), n)
			last = n
		}
	}
	update()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				update()
			case <-stop:
				update()
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

type sharedProgress struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *sharedProgress) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}
