package bracket

import (
	"bytes"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

var altReports = map[byte]string{
	']': "\x1b[93;3u",
	'P': "\x1b[112;4u",
	'X': "\x1b[120;4u",
	'^': "\x1b[94;3u",
	'_': "\x1b[95;3u",
}

// AltReport disambiguates an Alt key that also starts a control string.
func AltReport(key byte) string { return altReports[key] }

// UV starts a separate timeout after receiving its input. Keep ambiguous
// text in the terminal reader until it can be released as explicit keys.
// Numeric OSC, DCS replies and graphics reports have their own deadline.
func altText(p []byte) bool {
	if len(p) < 2 || len(p) > MaxPrefix || p[0] != ansi.ESC || AltReport(p[1]) == "" {
		return false
	}
	return len(p) == 2 || !possibleReply(p[1], p[2]) && ordinaryText(p[2:])
}

func possibleReply(kind, b byte) bool {
	switch kind {
	case ']':
		return b >= '0' && b <= '9'
	case 'P':
		return b > ' ' && b <= '?'
	case '_':
		return b == 'G'
	}
	return false
}

func ordinaryText(data []byte) bool {
	for len(data) > 0 {
		code, n := utf8.DecodeRune(data)
		if code < ' ' || code == utf8.RuneError && n == 1 || code == 0x9c {
			return false
		}
		data = data[n:]
	}
	return true
}

func textTail(p []byte) int {
	data := bytes.TrimSuffix(p, []byte{ansi.ESC})
	if i := bytes.LastIndexByte(data, ansi.ESC); i >= 0 && altText(data[i:]) {
		return len(p) - i
	}
	return 0
}

func releaseText(p []byte) []byte {
	return append([]byte(AltReport(p[1])), p[2:]...)
}

func minDeadline(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (p *Prefix) hasText() bool {
	return len(p.data) > 0 && textTail(p.data) == len(p.data)
}

func (p *Prefix) resumeText(more []byte, now time.Time) []byte {
	p.last = now
	if p.data[len(p.data)-1] == ansi.ESC && more[0] != '\\' {
		text := releaseText(p.data[:len(p.data)-1])
		return p.release(append(append(text, ansi.ESC), more...))
	}
	p.data = append(p.data, more...)
	if p.hasText() {
		return nil
	}
	return p.release(p.data)
}
