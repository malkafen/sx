package tui

import (
	"bytes"
	"strconv"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// UV consumes the ESC that cancels a control string. Remember only a
// bounded prefix until the next key or control terminator.
type pasteControl struct {
	kind                   byte
	typing                 []byte
	last, replyDeadline    time.Time
	intermediate           bool
	params                 int
	esc, body              bool
	reply, started, waited bool
	oscCommand, oscDigits  bool
	pendingEsc, lastCR     bool
}

// UV can still hold the previous read when our escape timer expires.
// This C1 PM terminates a pending string or decodes as a standalone
// event. Quoting 0xff in control payloads reserves this suffix for sx.
const altBoundary = "\x9e\xff\x9c"

func (r *pasteReader) resumeControl(dst, src []byte) []byte {
	c := &r.control
	if c.kind == 0 || len(src) == 0 || splitEnd(src) {
		return dst
	}
	now := time.Now()
	due := c.replyDue(now)
	if !r.drainLateReply(now, src, due) && !due {
		if c.replyDeadline.IsZero() && now.Sub(c.last) < uv.DefaultEscTimeout || !c.startsInput(src) {
			return dst
		}
	}
	dst = r.finishAlt(dst)
	*c = pasteControl{}
	return dst
}

// The first pause can start UV's one-second reply timer. At exact
// equality UV needs another tick. If no pause has spanned both ticks,
// end the ambiguity while UV must still have the text, before another
// short read can cross the deadline and cause a duplicate replay.
func (c *pasteControl) replyDue(now time.Time) bool {
	if !c.reply {
		return false
	}
	idle := now.Sub(c.last)
	if idle >= uv.DefaultEscTimeout && c.replyDeadline.IsZero() {
		c.replyDeadline = c.last.Add(uv.DefaultEscTimeout + time.Second)
	}
	if c.replyDeadline.IsZero() {
		return false
	}
	if idle > 2*uv.DefaultEscTimeout {
		c.waited = true
	}
	if !c.waited {
		now = now.Add(2 * uv.DefaultEscTimeout)
	}
	return !now.Before(c.replyDeadline)
}

// UV can release an incomplete reply even while it keeps arriving.
// A late tail still belongs to the reply until a key or terminator.
func (r *pasteReader) drainLateReply(now time.Time, src []byte, due bool) bool {
	c := &r.control
	// UV can start its one-second wait on the second escape tick.
	if !c.reply || now.Sub(c.last) >= time.Second+2*uv.DefaultEscTimeout {
		return false
	}
	kind := byte(ansi.OSC)
	switch c.kind {
	case 'P':
		kind = ansi.DCS
	case '_':
		kind = ansi.APC
	}
	s := shortReply{kind: kind, last: now}
	key, ended := s.controlSuffix(src)
	if !due && !key || legacyTyping(string(c.typing)) && !c.splitOSC(src) {
		return false
	}
	s.until = c.replyDeadline.Add(time.Second)
	if c.replyDeadline.IsZero() {
		s.until = now.Add(time.Second)
	}
	s.resumePayload(c, src, ended)
	r.short = s
	return true
}

func (c *pasteControl) splitOSC(src []byte) bool {
	return c.oscDigits && bytes.HasPrefix(bytes.TrimLeft(src, "0123456789"), []byte(";"))
}

func (r *pasteReader) finishAlt(dst []byte) []byte {
	c := &r.control
	// A later semicolon confirmed the OSC command. Cancel the numeric
	// prefix without letting UV or the Alt fallback replay it as typing.
	if c.oscDigits && r.short.kind == ansi.OSC {
		return append(dst, ansi.PM, ansi.CAN)
	}
	if !c.reply {
		return append(dst, altBoundary...)
	}
	if !c.waited {
		return c.interruptReply(dst)
	}
	// An ESC interrupts UV's reply wait. A canceled PM produces no
	// event even if UV already delivered the text between reads.
	return append(dst, "\x1b^\x18"...)
}

// A new read can contain text before a paste or more of a terminal
// reply. C1 bytes inside a UTF-8 rune are text.
func (c *pasteControl) startsInput(src []byte) bool {
	for len(src) > 0 {
		switch b := src[0]; {
		case b == ansi.ESC:
			return len(src) > 1 && src[1] != '\\' && !splitEnd(src)
		case b == ansi.CSI || replyKey(b):
			return true
		case b < ansi.SP || b == ansi.ST:
			return c.controlKey(b)
		case c.reply:
			// A later CSI must see the full reply header and payload.
			return false
		}
		_, n := utf8.DecodeRune(src)
		src = src[n:]
	}
	return true
}

// UV waits a full second for a partial reply. CAN cancels OSC and APC,
// while only ST ends a DCS body without consuming the following Escape.
func (c *pasteControl) interruptReply(dst []byte) []byte {
	if !c.body {
		return append(dst, altBoundary...)
	}
	if c.kind == 'P' {
		return c.interrupt(append(dst, ansi.ST))
	}
	// The PM also absorbs CAN if the reply timed out between reads.
	return c.interrupt(append(dst, ansi.PM, ansi.CAN))
}

func (c *pasteControl) appendByte(dst []byte, b byte, c1 bool) []byte {
	switch {
	case c.esc:
		dst = c.afterEscape(dst, b)
	case b == ansi.ESC:
		c.esc = true
	case b == ansi.CSI && c1 && c.body:
		dst = c.interrupt(append(dst, ansi.ESC))
		*c = pasteControl{}
	case c.kind != 0 && c.controlKey(b):
		dst = c.interruptControl(dst)
	case c.kind != 0:
		return c.payload(dst, b, c1)
	}
	return append(dst, b)
}

func (c *pasteControl) data(b byte) {
	if !c.started {
		c.started = true
		c.reply = c.replyStart(b)
	}
	switch {
	case b == ansi.ST, c.kind == ']' && b == ansi.BEL:
		*c = pasteControl{}
	case c.kind == 'P':
		c.dcs(b)
	case b == ansi.CAN || b == ansi.SUB:
		*c = pasteControl{}
	case c.kind == ']':
		c.body = c.reply
	default:
		c.body = true
	}
}

// UV gives partial OSC, DCS and graphics replies a longer timeout.
func (c *pasteControl) replyStart(b byte) bool {
	switch c.kind {
	case ']':
		return b >= '0' && b <= '9'
	case 'P':
		return b > ' ' && b <= '?'
	case '_':
		return b == 'G'
	}
	return false
}

func (r *pasteReader) controlByte(dst []byte, b byte) []byte {
	c1 := r.marker.C1()
	if b == ansi.CSI && c1 && r.control.beforeBody() {
		dst = r.control.interruptControl(dst)
	}
	return r.control.appendByte(dst, b, c1)
}

// UV scans even a nonnumeric OSC for a terminator and can swallow a C1 CSI.
func (c *pasteControl) beforeBody() bool {
	return c.kind != 0 && !c.body && !c.esc
}

func (c *pasteControl) observe(src []byte) {
	if c.kind != 0 && len(src) != 0 {
		c.last = time.Now()
		c.lastCR = src[len(src)-1] == '\r'
	}
}

func (c *pasteControl) afterEscape(dst []byte, b byte) []byte {
	if b != '\\' && c.body {
		dst = append(c.interrupt(dst), ansi.ESC)
	}
	*c = pasteControl{esc: b == ansi.ESC}
	switch b {
	case ']', 'P', '_', '^', 'X':
		c.kind = b
	}
	return dst
}

// UV scans control strings byte by byte. A continuation byte in a valid
// UTF-8 rune can equal ST. Quote it only inside a control payload. The
// original text is kept for keys that interrupt the string.
func (c *pasteControl) payload(dst []byte, b byte, c1 bool) []byte {
	if c.altUnicode(b) {
		return append(c.interruptControl(dst), b)
	}
	c.remember(b)
	if c.kind != 'P' || c.body {
		if b == ansi.ST && !c1 {
			return append(dst, 0xff, 's')
		}
		if b == 0xff {
			return append(dst, 0xff, 'f')
		}
	}
	c.data(b)
	// UV's timer accepts parameter bytes after intermediate bytes
	// even though its DCS decoder rejects them. An explicit key
	// releases the invalid header without waiting for a reply.
	if c.kind == 0 && b >= '0' && b <= '?' {
		return appendPlainRune(dst, rune(b))
	}
	return append(dst, b)
}

func (c *pasteControl) altUnicode(b byte) bool {
	if c.kind != ']' || c.body || b < 0xc2 || b > 0xf4 {
		return false
	}
	// OSC l, OSC L and an empty OSC command can contain UTF-8 text.
	return len(c.typing) == 0 || c.typing[2] != 'l' && c.typing[2] != 'L' && c.typing[2] != ';'
}

// UV releases an invalid DCS header as soon as the first byte
// outside its grammar arrives. Only a valid final byte starts a body.
func (c *pasteControl) dcs(b byte) {
	if c.body {
		return
	}
	switch {
	case b < ' ' || b > '~':
		*c = pasteControl{}
	case b >= '@':
		c.body = true
	case b < '0':
		c.intermediate = true
	case c.intermediate || c.params >= 16:
		*c = pasteControl{}
	case b == ':' || b == ';':
		c.params++
	}
}

func appendPlainRune(dst []byte, code rune) []byte {
	dst = append(dst, "\x1b[27;1;"...)
	dst = strconv.AppendInt(dst, int64(code), 10)
	return append(dst, '~')
}

// An ESC at the end of an attached record may be the start of ST.
// Wait for its second byte before cancelling a possible OSC reply.
func (c *pasteControl) resumeEscape(src []byte) []byte {
	if !c.pendingEsc || len(src) == 0 {
		return src
	}
	c.pendingEsc = false
	return append([]byte{ansi.ESC}, src...)
}

func (r *pasteReader) report(dst, data []byte) ([]byte, int) {
	if r.control.kind != ']' {
		return r.keyReport(dst, data)
	}
	if len(data) == 1 && data[0] == ansi.ESC {
		r.control.pendingEsc = true
		return dst, 1
	}
	// UV can release an interrupted OSC as keys, including the quoted
	// continuation bytes. Cancel it before forwarding any other report.
	if !splitEnd(data) && !bytes.HasPrefix(data, []byte("\x1b\\")) {
		dst = r.control.interruptControl(dst)
	}
	return r.keyReport(dst, data)
}
