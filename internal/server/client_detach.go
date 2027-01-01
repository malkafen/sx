package server

import (
	"bytes"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/bracket"
	"github.com/malkafen/sx/internal/ttyio"
)

// A disconnect can interrupt Bubble Tea's startup query or the DA1 request
// it sends to drain replies on shutdown. The server cannot see a blocked client write.
type terminalQueries struct {
	mode, devices terminalQuery
	completed     bool
	marker        bracket.Marker
	paste         bool
}

// The output relay records requests. Only the input reader advances each
// match. The detach deadline is checked after both relays have stopped.
type terminalQuery struct {
	sent    time.Time
	pending atomic.Int64
	matched int
}

func queryCounts(p []byte) (int, int) {
	mode := bytes.Count(p, []byte(ansi.RequestModeSynchronizedOutput))
	devices := bytes.Count(p, []byte(ansi.RequestPrimaryDeviceAttributes)) + bytes.Count(p, []byte("\x1b[0c"))
	return mode, devices
}

// The input relay can answer before Write returns. Reserve requests
// first, then account only for the bytes written to the terminal.
func (q *terminalQueries) write(p []byte, out io.Writer) {
	mode, devices := queryCounts(p)
	if mode == 0 && devices == 0 {
		_, _ = out.Write(p)
		return
	}
	q.mode.pending.Add(int64(mode))
	q.devices.pending.Add(int64(devices))
	n, _ := out.Write(p)
	if n < len(p) {
		m, d := queryCounts(p[:n])
		q.mode.remove(mode - m)
		q.devices.remove(devices - d)
		mode, devices = m, d
	}
	if mode > 0 {
		q.mode.sent = time.Now()
	}
	if devices > 0 {
		q.devices.sent = time.Now()
	}
}

func (q *terminalQuery) remove(n int) {
	for n > 0 {
		left := q.pending.Load()
		if left == 0 || q.pending.CompareAndSwap(left, max(0, left-int64(n))) {
			return
		}
	}
}

func (q *terminalQuery) answer() {
	q.remove(1)
	q.matched = 0
}

// A paste or UTF-8 rune can start before a request. A report can straddle
// the disconnect and finish in the synchronous terminal drain.
func (q *terminalQueries) observe(p []byte) {
	waiting := q.mode.pending.Load() > 0 || q.devices.pending.Load() > 0
	for _, b := range p {
		if q.marker.Feed(b, q.paste) > 0 {
			q.paste = !q.paste
			q.mode.matched, q.devices.matched = 0, 0
			continue
		}
		if waiting && !q.paste {
			q.match(b)
		}
	}
}

func (q *terminalQueries) match(b byte) {
	switch {
	case b == ansi.ESC:
		q.mode.matched, q.devices.matched = 1, 1
	case b == ansi.CSI && q.marker.C1():
		q.mode.matched, q.devices.matched = 2, 2
	default:
		q.mode.modeByte(b)
		q.devices.deviceByte(b)
	}
}

func (q *terminalQuery) modeByte(b byte) {
	const prefix = "\x1b[?2026;"
	const report = prefix + "0$y"
	if b == report[q.matched] || (q.matched == len(prefix) && b >= '0' && b <= '4') {
		q.matched++
		if q.matched == len(report) {
			q.answer()
		}
	} else {
		q.matched = 0
	}
}

func (q *terminalQuery) deviceByte(b byte) {
	const prefix = "\x1b[?"
	const number = len(prefix) + 1
	switch {
	case q.matched < len(prefix) && b == prefix[q.matched]:
		q.matched++
	case q.matched >= len(prefix) && b >= '0' && b <= '9':
		q.matched = number
	case q.matched == number && b == ';':
		q.matched = len(prefix)
	case q.matched == number && b == 'c':
		q.answer()
	default:
		q.matched = 0
	}
}

// On successful exit the server already waited for replies. Credit the
// time since the client actually delivered each query to the terminal.
func (q *terminalQuery) budget(start time.Time, completed bool) time.Duration {
	if q.pending.Load() == 0 || start.Sub(q.sent) >= time.Second {
		return 0
	}
	const limit = 500 * time.Millisecond
	if completed {
		return limit - start.Sub(q.sent)
	}
	return limit
}

func (q *terminalQueries) restore(in *os.File, state *term.State) {
	if state == nil || ttyio.Background(int(in.Fd())) {
		return
	}
	q.drain(in)
	if !ttyio.Background(int(in.Fd())) {
		_ = term.Restore(int(in.Fd()), state)
	}
}

func (q *terminalQueries) pollMillis(start time.Time) int {
	mode := q.mode.budget(start, q.completed)
	devices := q.devices.budget(start, q.completed)
	left := max(mode, devices) - time.Since(start)
	return int((max(0, left) + time.Millisecond - 1) / time.Millisecond)
}

func (q *terminalQueries) drain(in *os.File) {
	fds := []unix.PollFd{{Fd: int32(in.Fd()), Events: unix.POLLIN}}
	var buf [128]byte
	start := time.Now()
	for ms := q.pollMillis(start); ms > 0; ms = q.pollMillis(start) {
		ready, err := unix.Poll(fds, ms)
		if err == unix.EINTR {
			continue
		}
		if err != nil || ready == 0 || ttyio.Background(int(in.Fd())) {
			return
		}
		n, err := ttyio.ReadReady(in, buf[:])
		if err != nil {
			return
		}
		q.observe(buf[:n])
	}
}
