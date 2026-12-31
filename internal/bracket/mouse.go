package bracket

import (
	"bytes"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// X10 returns the size of a legacy mouse report, -1 for a missing
// button or coordinate byte, and zero for other terminal input.
func X10(p []byte) int {
	var size int
	switch {
	case bytes.HasPrefix(p, []byte("\x1b[M")):
		size = 6
	case bytes.HasPrefix(p, []byte("\x9bM")):
		size = 5
	default:
		return 0
	}
	for _, b := range p[size-3 : min(size, len(p))] {
		if b < 0x20 {
			return 0
		}
	}
	if len(p) < size {
		return -1
	}
	return size
}

// X10 coordinates are raw bytes, even when they look like a CSI
// introducer or the start of a UTF-8 rune.
func afterMouse(p []byte) ([]byte, int) {
	start := max(0, len(p)-MaxPrefix-6)
	if bytes.IndexByte(p[start:], 'M') < 0 {
		return p, 0
	}
	for i := start; i < len(p)-1; i++ {
		size := X10(p[i:])
		if size == 0 {
			continue
		}
		if p[i] == ansi.CSI {
			if _, n := utf8.DecodeLastRune(p[:i+1]); n != 1 {
				continue
			}
		}
		if size < 0 {
			return nil, len(p) - i
		}
		p = p[i+size:]
		i = -1
	}
	return p, 0
}
