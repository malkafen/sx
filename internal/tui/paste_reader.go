package tui

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/bracket"
	"github.com/malkafen/sx/internal/ttyio"
)

// Ultraviolet decodes escape sequences inside a paste as terminal events.
// Pass only the body as hex and undo it at the program's input filter.
// Keep the terminal interface but omit Name. An outer cancelreader poll
// would strand a buffered key until the terminal becomes readable again.
type pasteReader struct {
	File             *os.File
	pending          bracket.Prefix
	buffered         []byte
	reading          sync.Mutex
	quitting         atomic.Bool
	started, stopped bool
	prepare          bool
	beforeRestore    func()
	marker           bracket.Marker
	control          pasteControl
	short            shortReply
	open, expandEnd  bool
	held             [len(ansi.BracketedPasteEnd)]byte
	n                int
}

// On Unix, Bubble Tea only asks for the input descriptor after reading
// starts to restore termios. This also happens on errors without QuitMsg.
// Join the final raw read before canonical mode disables VTIME.
func (r *pasteReader) Fd() uintptr {
	r.reading.Lock()
	if r.started || r.quitting.Load() {
		r.stopped = true
		if r.beforeRestore != nil {
			r.beforeRestore()
		}
	}
	stopped := r.stopped
	r.reading.Unlock()
	fd := r.File.Fd()
	// Returning a closed descriptor skips Bubble Tea's termios restore.
	if stopped && ttyio.Background(int(fd)) {
		return ^uintptr(0)
	}
	return fd
}

func (r *pasteReader) Write(p []byte) (int, error) { return r.File.Write(p) }
func (r *pasteReader) Close() error                { return r.File.Close() }

func (r *pasteReader) Read(p []byte) (int, error) {
	// Bubble Tea may start draining terminal replies before its old
	// input reader has finished. Only one reader can own the parser.
	drain := r.quitting.Load()
	if !r.reading.TryLock() {
		if !r.quitting.Load() {
			return 0, io.ErrClosedPipe
		}
		r.reading.Lock()
	}
	defer r.reading.Unlock()
	if r.stopped {
		return 0, io.EOF
	}
	r.started = true
	if len(p) < bracket.MaxPrefix+len(bracket.Escape)+2*len(r.held) {
		return 0, io.ErrShortBuffer
	}
	if r.prepare {
		if err := ttyio.PollReads(int(r.File.Fd())); err != nil {
			return 0, err
		}
		r.prepare = false
	}
	if drain {
		return r.batch(p, true)
	}
	return r.readKeys(p)
}

func (r *pasteReader) readKeys(p []byte) (int, error) {
	if len(r.buffered) > 0 {
		return r.deliver(p, r.buffered), nil
	}
	if r.pending.Deadline().IsZero() {
		n, err := r.batch(p, false)
		if n > 0 || err != nil || r.pending.Deadline().IsZero() {
			return n, err
		}
	}
	data, err := r.complete(nil, 0)
	out := r.finishPrefix(r.encode(p[:0:len(p)], data))
	// UV ignores bytes returned alongside EOF.
	if len(out) > 0 && err == io.EOF {
		err = nil
	}
	return r.deliver(p, out), err
}

func (r *pasteReader) batch(p []byte, drain bool) (int, error) {
	// Let cancelreader check for cancellation on an idle terminal.
	// Empty reads more frequent than UV's escape timeout postpone it.
	ready, err := r.inputReady(drain)
	if !ready || err != nil {
		return 0, err
	}
	// The shutdown reader only parses terminal replies. The paste parser
	// would hold a partial DA1 reply and drop it on seeing quitting.
	if drain {
		return ttyio.ReadReady(r.File, p)
	}
	// A run of Escapes expands fivefold. A split closing delimiter
	// can also release previously buffered paste bytes as hex.
	var src [2048]byte
	size := min(len(src), (len(p)-2*len(r.held))/len(bracket.Escape))
	n, err := ttyio.ReadReady(r.File, src[:size])
	return r.deliver(p, r.split(p[:0:len(p)], src[:n])), err
}

func (r *pasteReader) split(dst, data []byte) []byte {
	pos := len(data) - bracket.Tail(data)
	dst = r.encode(dst, data[:pos])
	if r.open {
		return r.encode(dst, data[pos:])
	}
	dst = r.finishPrefix(dst)
	if pos < len(data) {
		r.pending = bracket.Hold(data[pos:])
	}
	return dst
}

func (r *pasteReader) encode(dst, src []byte) []byte {
	src = r.control.resumeEscape(r.short.resume(src))
	dst, src = r.resumeTyping(dst, src)
	expand := r.control.resume(src)
	for j := 0; j < len(src); j++ {
		b := src[j]
		if !r.open && b == ansi.ESC && r.marker.Interrupted(src, j) {
			dst = r.finishPrefix(dst)
		}
		mark := r.marker.Feed(b, r.open)
		if r.open {
			dst = r.pasteByte(dst, b, mark > 0)
			continue
		}
		if n := r.discardReply(src[j:]); n > 0 {
			j += n - 1
			continue
		}
		if r.startsReport(b) {
			var n int
			dst, n = r.report(dst, src[j:])
			if n > 0 {
				j += n - 1
				r.marker = bracket.Marker{}
				continue
			}
		}
		dst = r.controlByte(dst, b, j == 0 && expand)
		r.open = mark > 0
	}
	r.control.observe(src)
	return dst
}

func (r *pasteReader) pasteByte(dst []byte, b byte, end bool) []byte {
	r.held[r.n] = b
	r.n++
	if end {
		if r.expandEnd {
			dst = append(dst, ansi.BracketedPasteEnd...)
		} else {
			dst = append(dst, r.held[:r.n]...)
		}
		r.n, r.open, r.expandEnd = 0, false, false
		return dst
	}
	n := r.n - r.marker.Pending()
	dst = hex.AppendEncode(dst, r.held[:n])
	r.n = copy(r.held[:], r.held[n:r.n])
	return dst
}

// UV clears Text on legacy Alt and a multi-rune key has no usable Code.
// Bind Alt to the first non-ASCII rune before UV can join it to the next
// read. XTerm modifyOtherKeys leaves private-use code points intact.
func appendAltRune(dst []byte, code rune) []byte {
	dst = append(dst, "\x1b[27;3;"...)
	dst = strconv.AppendInt(dst, int64(code), 10)
	return append(dst, '~')
}

// Read one byte at a time so a completed opening never consumes body bytes.
func (r *pasteReader) complete(buf []byte, n int) ([]byte, error) {
	if n > 0 {
		r.pending = bracket.Hold(buf[:n])
	}
	r.pending.AllowLegacyAlt()
	var next [1]byte
	for !r.pending.Deadline().IsZero() {
		ready, err := r.readable(r.pending.Deadline())
		if r.quitting.Load() {
			r.pending = bracket.Prefix{}
			return nil, err
		}
		if !ready || err != nil {
			return r.pending.Expire(), err
		}
		n, err := ttyio.ReadReady(r.File, next[:])
		if n == 0 || err != nil {
			return r.pending.Expire(), err
		}
		if data := r.pending.Resume(next[:]); len(data) > 0 {
			return r.retain(data), nil
		}
	}
	return nil, nil
}

func (r *pasteReader) retain(data []byte) []byte {
	if n := bracket.Tail(data); n > 0 {
		pos := len(data) - n
		r.pending = bracket.Hold(data[pos:])
		return data[:pos]
	}
	return data
}

func (r *pasteReader) poll(ms int) (bool, error) {
	fds := []unix.PollFd{{Fd: int32(r.File.Fd()), Events: unix.POLLIN}}
	end := time.Now().Add(time.Duration(ms) * time.Millisecond)
	for ms > 0 {
		ready, err := unix.Poll(fds, ms)
		if ready > 0 && ttyio.Background(int(fds[0].Fd)) {
			time.Sleep(20 * time.Millisecond)
			return false, nil
		}
		if err != unix.EINTR {
			return ready > 0, err
		}
		ms = int(time.Until(end).Milliseconds()) + 1
	}
	return false, nil
}

func (r *pasteReader) readable(end time.Time) (bool, error) {
	for left := time.Until(end); left > 0; left = time.Until(end) {
		if r.quitting.Load() {
			return false, nil
		}
		ready, err := r.poll(min(int(left.Milliseconds())+1, 20))
		if ready || err != nil {
			return ready, err
		}
	}
	return false, nil
}

// An expired prefix must not combine with the next read in Ultraviolet.
// Disambiguate valid keys and discard unterminated CSI reports.
func (r *pasteReader) finishPrefix(out []byte) []byte {
	n := r.marker.Pending()
	if n == 0 || r.open {
		return out
	}
	r.marker = bracket.Marker{}
	r.control = pasteControl{}
	tail := out[len(out)-n:]
	return append(out[:len(out)-n], bracket.Expired(tail)...)
}

func (r *pasteReader) startsReport(b byte) bool {
	return b == ansi.ESC || b == ansi.CSI && r.marker.C1()
}

// UV emits both F3 and a cursor position for a first-row CPR.
// Use the extended report so the terminal response cannot type a key.
func (r *pasteReader) keyReport(dst, data []byte) ([]byte, int) {
	if n := bracket.LongReply(data); n > 0 {
		return r.control.beforeReport(dst), n
	}
	if n := bracket.X10(data); n > 0 {
		dst = append(r.control.beforeReport(dst), "\x1b[M"...)
		return append(dst, data[n-3:n]...), n
	}
	if n := bracket.CursorReply(data); n > 0 {
		start := 2
		if data[0] == ansi.CSI {
			start = 1
		}
		dst = append(r.control.beforeReport(dst), "\x1b[?"...)
		return append(dst, data[start:n]...), n
	}
	if data[0] != ansi.ESC {
		return dst, 0
	}
	if r.control.kind != 0 && splitEnd(data) {
		r.control = pasteControl{}
		return append(dst, ansi.ESC, '\\'), len(bracket.Escape) + 1
	}
	if key, n := bracket.LegacyKey(data); n != 0 {
		return append(r.control.beforeReport(dst), key...), n
	}
	if code, n := utf8.DecodeRune(data[1:]); n > 1 {
		return appendAltRune(r.control.beforeReport(dst), code), n + 1
	}
	return dst, 0
}

// A split ST can arrive from either reader with its ESC encoded as a key.
func splitEnd(src []byte) bool {
	return bytes.HasPrefix(src, []byte(bracket.Escape+"\\"))
}

// UV starts its timeout after receiving a read. At expiry the previous
// Alt key may still be buffered there. An explicit key ends the wait
// without replaying an Alt key that has already been delivered.
func (r *pasteReader) resumeTyping(dst, src []byte) ([]byte, []byte) {
	c := &r.control
	if c.kind == 0 || c.started || time.Since(c.last) < uv.DefaultEscTimeout {
		return dst, src
	}
	code, n := utf8.DecodeRune(src)
	if code < 0x20 || code == utf8.RuneError || code == 0x7f {
		return dst, src
	}
	*c = pasteControl{}
	r.marker = bracket.Marker{}
	return appendPlainRune(dst, code), src[n:]
}

// An idle fallback reader must release the parser quickly on exit,
// even if there are no replies to drain.
func (r *pasteReader) inputReady(drain bool) (bool, error) {
	if drain {
		return r.poll(20)
	}
	ready, err := r.readable(time.Now().Add(150 * time.Millisecond))
	return ready && !r.quitting.Load(), err
}
