package tui

import (
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

// UV consumes the Escape that interrupts an unfinished control string.
// Supply that byte even when the next key is translated before decoding.
func (c *pasteControl) beforeReport(dst []byte) []byte {
	if c.body {
		dst = c.interrupt(append(dst, ansi.ESC))
	}
	*c = pasteControl{}
	return dst
}

func (c *pasteControl) interrupt(dst []byte) []byte {
	if legacyTyping(string(c.typing)) {
		return c.replayAlt(dst)
	}
	return dst
}

func (c *pasteControl) controlKey(b byte) bool {
	if b == 3 {
		return true
	}
	if c.oscCommand || b >= 0x20 || b == ansi.BEL && c.kind == ']' {
		return false
	}
	return (len(c.typing) == 0 || legacyTyping(string(c.typing)))
}

// A control string can swallow an interrupt when it is later canceled.
// End it before the next byte can change how UV decodes Ctrl+C.
func (c *pasteControl) interruptControl(dst []byte) []byte {
	if c.kind == 'P' && !c.body {
		*c = pasteControl{}
		return dst
	}
	if c.kind == 'P' {
		dst = append(dst, ansi.ESC)
	} else {
		dst = append(dst, ansi.CAN)
	}
	if len(c.typing) > 0 && !legacyTyping(string(c.typing)) {
		*c = pasteControl{}
		return dst
	}
	return c.replayAlt(dst)
}

func (c *pasteControl) replayAlt(dst []byte) []byte {
	dst = append(dst, bracket.AltReport(c.kind)...)
	if len(c.typing) > 2 {
		dst = append(dst, c.typing[2:]...)
	}
	*c = pasteControl{}
	return dst
}

const maxLegacyInput = 4096

// OSC title and icon replies can look like Alt+] followed by arbitrary
// text until the terminator arrives. Bound replay by the login text budget
// plus the two-byte introducer. One extra byte marks a rejected prefix.
func legacyLimit(kind byte) int {
	if kind == ']' {
		return typeAheadLimit + 2
	}
	return maxLegacyInput
}

func (c *pasteControl) remember(b byte) {
	if c.typing == nil {
		c.typing = []byte{ansi.ESC, c.kind}
	}
	if c.oscCommand || len(c.typing) > legacyLimit(c.kind) {
		return
	}
	if c.kind == ']' {
		c.oscCommand = c.oscDigits && b == ';'
		c.oscDigits = (len(c.typing) == 2 || c.oscDigits) && b >= '0' && b <= '9'
	}
	c.typing = append(c.typing, b)
}

// A recovered Alt sequence may have started in an earlier read.
func (r *pasteReader) deliver(p, out []byte) int {
	r.buffered = nil
	n := copy(p, out)
	if n < len(out) {
		r.buffered = out[n:]
	}
	return n
}
