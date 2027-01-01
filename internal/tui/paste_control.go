package tui

import (
	"bytes"
	"strconv"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// UV consumes the ESC that cancels a control string. Remember only a
// bounded prefix until the next key or control terminator.
type pasteControl struct {
	kind                  byte
	typing                []byte
	last                  time.Time
	intermediate          bool
	params                int
	esc, body             bool
	reply, started        bool
	oscCommand, oscDigits bool
	pendingEsc            bool
}

// UV resolves a bare introducer as an Alt key on timeout. A new
// escape sequence also ends its wait for a longer terminal reply.
func (c *pasteControl) resume(src []byte) bool {
	if c.kind == 0 || len(src) == 0 || time.Since(c.last) < uv.DefaultEscTimeout {
		return false
	}
	if splitEnd(src) {
		return false
	}
	if !c.reply || time.Since(c.last) >= time.Second {
		*c = pasteControl{}
		return false
	}
	if src[0] == ansi.ESC || src[0] == ansi.CSI {
		*c = pasteControl{}
		return src[0] == ansi.CSI
	}
	return false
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

// UV interrupts a pending reply only when the next read begins with ESC.
// An expanded paste opener also needs its matching seven-bit terminator.
func (r *pasteReader) controlByte(dst []byte, b byte, expand bool) []byte {
	c1 := r.marker.C1()
	if b == ansi.CSI && c1 && r.control.beforeBody() {
		dst = r.control.interruptControl(dst)
	}
	if b == ansi.ESC || b == ansi.CSI && c1 {
		r.expandEnd = expand && c1
	}
	if expand && c1 {
		return append(dst, ansi.ESC, '[')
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
