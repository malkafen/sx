package bracket

import (
	"bytes"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Interrupted reports whether src[j] starts a new sequence before the
// pending one in this chunk finished.
func (m *Marker) Interrupted(src []byte, j int) bool {
	if src[j] != ansi.ESC || m.width == 0 || j < m.width {
		return false
	}
	return src[j-1] != ansi.ESC || !legacyAlt(src[j:])
}

func controlTail(data []byte, i int) int {
	if i > 0 && data[i-1] == ansi.ESC && data[i] == ansi.ESC && reportLen(data[i:]) < 0 {
		return len(data) - i + 1
	}
	if match(data[i:]) < 0 {
		return len(data) - i
	}
	return 0
}

func legacyAlt(seq []byte) bool {
	n := reportLen(seq)
	if n <= 0 {
		return n < 0
	}
	if ConsoleKey(seq) != "" {
		return true
	}
	var decoder uv.EventDecoder
	size, event := decoder.Decode(seq[:n])
	k, ok := event.(uv.KeyPressEvent)
	if !ok || size != n {
		return false
	}
	return k.Code >= uv.KeyUp && k.Code <= uv.KeyEnd ||
		k.Code >= uv.KeyF1 && k.Code <= uv.KeyF63 || k.Code == uv.KeyTab
}

// reportLen returns -1 while the keyboard report can still grow.
func reportLen(seq []byte) int {
	if ConsoleKey(seq) != "" {
		return 4
	}
	if consolePrefix(seq) {
		return -1
	}
	return standardReportLen(seq)
}

func standardReportLen(seq []byte) int {
	if len(seq) == 1 {
		return -1
	}
	if seq[1] != '[' && seq[1] != 'O' {
		return 0
	}
	for j := 2; j < min(len(seq), MaxPrefix); j++ {
		b := seq[j]
		if b >= '0' && b <= '9' || b == ';' {
			continue
		}
		if bytes.IndexByte([]byte("ABCDEFHPQRSZabcd~^@$"), b) >= 0 {
			return j + 1
		}
		return 0
	}
	if len(seq) >= MaxPrefix {
		return 0
	}
	return -1
}

func (p *Prefix) incomplete() bool {
	return p.split == 0 && (partialAlt(p.data) || p.alt && reportLen(p.data) < 0)
}

// AllowLegacyAlt enables a second Escape to begin a keyboard report when
// the caller can buffer a fresh partial key from the result of Resume.
func (p *Prefix) AllowLegacyAlt() {
	p.legacy = true
}

func (p *Prefix) interrupt(more []byte, now time.Time) []byte {
	if p.legacy && string(p.data) == "\x1b" && now.Sub(p.last) < altWait {
		data := append(p.data, more...)
		return p.release(data)
	}
	return append(p.Expire(), more...)
}

func (p *Prefix) release(data []byte) []byte {
	alt := p.alt
	*p = Prefix{}
	if alt {
		return append([]byte(Escape), data...)
	}
	return data
}
