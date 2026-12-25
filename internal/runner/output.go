package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// ErrOutputInterrupted means ssh ran but cancellation cut off its output.
var ErrOutputInterrupted = errors.New("output interrupted")

// OutputContext bounds waits for a reader after the ssh context is canceled.
// A normal exit leaves the reader as much time as it needs.
func OutputContext(ctx context.Context) (context.Context, context.CancelFunc) {
	wait, cancel := context.WithCancel(context.Background())
	grace := timeoutGrace
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(grace, cancel) })
	return wait, func() {
		stop()
		cancel()
	}
}

// Cmd.Wait stops watching the context when ssh exits. A slow writer or
// a ProxyJump child holding a descriptor can outlive ssh.
type outputPipe struct {
	r, w     *os.File
	dst      io.Writer
	deadline time.Time
	late     bool
	err      error
}

func (p *outputPipe) Write(b []byte) (int, error) {
	n, err := p.dst.Write(b)
	if !p.deadline.IsZero() && !time.Now().Before(p.deadline) {
		p.late = true
	}
	p.err = err
	return n, err
}

func (p *outputPipe) copy(ctx context.Context, exited *atomic.Bool) {
	defer p.r.Close()
	grace := timeoutGrace
	stop := context.AfterFunc(ctx, func() {
		now := time.Now()
		until := now.Add(grace)
		if exited.Load() && p.empty() {
			until = now
		}
		if err := p.r.SetReadDeadline(until); err != nil {
			p.r.Close()
		}
	})
	defer stop()
	_, err := io.Copy(p, p.r)
	if p.err != nil {
		return
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		if p.empty() {
			return
		}
		p.late = true
		err = ErrOutputInterrupted
	}
	p.err = err
}

// A read deadline can fire before Read even tries the kernel. Only an
// empty pipe with no late writes is an idle jump host.
func (p *outputPipe) empty() bool {
	events, ok := p.poll()
	return ok && events&^unix.POLLHUP == 0
}

// A blocked destination can outlive all the processes writing to the pipe.
func (p *outputPipe) hasWriter() bool {
	events, ok := p.poll()
	return ok && events&unix.POLLHUP == 0
}

// File.Fd would switch the pipe to blocking mode during a concurrent Read.
func (p *outputPipe) poll() (int16, bool) {
	rc, err := p.r.SyscallConn()
	if err != nil {
		return 0, false
	}
	var pollErr error
	fds := []unix.PollFd{{Events: unix.POLLIN}}
	err = rc.Control(func(fd uintptr) {
		fds[0].Fd = int32(fd)
		for {
			_, pollErr = unix.Poll(fds, 0)
			if pollErr != unix.EINTR {
				return
			}
		}
	})
	return fds[0].Revents, err == nil && pollErr == nil
}

func startWithOutput(ctx context.Context, cmd *exec.Cmd, stdout, stderr io.Writer) ([]*outputPipe, error) {
	var pipes []*outputPipe
	deadline, _ := ctx.Deadline()
	connect := func(dst io.Writer) (io.Writer, error) {
		if _, ok := dst.(*os.File); ok || dst == nil {
			return dst, nil
		}
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		pipes = append(pipes, &outputPipe{r: r, w: w, dst: dst, deadline: deadline})
		return w, nil
	}
	var err error
	cmd.Stdout, err = connect(stdout)
	if err == nil {
		if stdout != nil && reflect.ValueOf(stdout).Comparable() && stdout == stderr {
			cmd.Stderr = cmd.Stdout
		} else {
			cmd.Stderr, err = connect(stderr)
		}
	}
	if err == nil {
		err = cmd.Start()
	}
	for _, p := range pipes {
		p.w.Close()
		if err != nil {
			p.r.Close()
		}
	}
	return pipes, err
}
