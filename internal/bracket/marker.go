// Package bracket recognizes paste markers across terminal reads.
package bracket

import (
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Marker recognizes one opening and closing pair. It must not be shared
// between terminals.
type Marker struct {
	recent         [utf8.UTFMax]byte
	mouse          int
	matched, width int
	params         bool
	short, eight   bool
}

// Feed returns the byte length of a complete marker, or zero.
// An 8-bit CSI can end a paste only if it started one. Inside UTF-8,
// 0x9b may also be a continuation byte.
func (m *Marker) Feed(b byte, closing bool) int {
	if m.mouse > 0 && b >= ' ' {
		m.mouse--
		m.recent = [utf8.UTFMax]byte{}
		return 0
	}
	m.mouse = 0
	if !closing && m.matched == 2 && b == 'M' {
		m.mouse = 3
	}
	copy(m.recent[:], m.recent[1:])
	m.recent[len(m.recent)-1] = b
	mark := ansi.BracketedPasteStart
	if closing {
		mark = ansi.BracketedPasteEnd
	}
	m.advance(b, mark, closing)
	if m.matched != len(mark) {
		return 0
	}
	n := m.width
	m.width, m.matched, m.params = 0, 0, false
	m.eight = !closing && m.short
	return n
}

// Pending counts the bytes that may still belong to a marker or Escape report.
func (m *Marker) Pending() int { return m.width }

// C1 reports whether the latest byte is a standalone C1 control.
func (m *Marker) C1() bool {
	b := m.recent[len(m.recent)-1]
	if b < 0x80 || b > 0x9f {
		return false
	}
	_, n := utf8.DecodeLastRune(m.recent[:])
	return n == 1 && splitRune(m.recent[:]) == 0
}

func (m *Marker) advance(b byte, mark string, closing bool) {
	switch {
	case b == ansi.ESC:
		m.matched, m.width, m.short, m.params = 1, 1, false, false
	case b == ansi.CSI && (!closing || m.eight):
		m.matched, m.width, m.params = 0, 0, false
		if m.C1() {
			m.matched, m.width, m.short = 2, 1, true
		}
	case b == mark[m.matched]:
		m.matched++
		m.width++
	case !closing && m.extension(b):
		m.width++
	default:
		m.matched, m.width, m.params = 0, 0, false
	}
}

func (m *Marker) extension(b byte) bool {
	if m.matched == 3 && m.width == 3 && !m.short && b == '7' {
		// CSI 27 can still become an explicit Escape, never a paste.
		m.matched = 0
		return true
	}
	return m.parameter(b)
}

// Ultraviolet parses the first opening parameter as a number, but
// searches for an exact closing delimiter in the paste body.
func (m *Marker) parameter(b byte) bool {
	if m.matched == 2 {
		return b == '0'
	}
	if m.matched != 5 {
		return false
	}
	if b == ';' || b == ':' {
		m.params = true
	}
	return m.params && b >= '0' && b <= ';'
}
