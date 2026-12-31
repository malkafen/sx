package bracket

import (
	"bytes"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A private mode or device report may arrive after the Alt key deadline.
// Resolve it before treating the trailing bytes as independent typing.
func report(data []byte) int {
	if n := X10(data); n != 0 {
		return n
	}
	if len(data) > 1 && data[0] == ansi.CSI {
		if data[1] == '?' || data[1] == '>' {
			return replyLen(data, 2)
		}
		return cursorReport(data, true)
	}
	if len(data) < 3 || !bytes.HasPrefix(data, []byte("\x1b[")) {
		return 0
	}
	if data[2] == '?' || data[2] == '>' {
		return replyLen(data, 3)
	}
	return cursorReport(data, true)
}

const maxReply = 1024

// replyLen returns zero on mismatch and -1 for a partial report.
func replyLen(data []byte, start int) int {
	for i := start; i < min(len(data), maxReply); i++ {
		switch b := data[i]; {
		case b >= '0' && b <= '9', b == ';':
		case strings.IndexByte("cuRm", b) >= 0:
			return i + 1
		case b == '$':
			if i+1 == len(data) {
				return -1
			}
			if data[i+1] == 'y' {
				return i + 2
			}
			return 0
		default:
			return 0
		}
	}
	if len(data) >= maxReply {
		return 0
	}
	return -1
}

// CursorReply returns the length of a CPR, -1 if incomplete
// or zero for unrelated input. Row 1, columns 2 to 8 share the xterm
// Shift, Alt and Ctrl encodings for F3 and keep their key interpretation.
func CursorReply(data []byte) int {
	return cursorReport(data, false)
}

func cursorReport(data []byte, keepKey bool) int {
	start := 2
	if len(data) > 1 && data[0] == ansi.CSI {
		start = 1
	} else if len(data) < 3 || !bytes.HasPrefix(data, []byte("\x1b[")) {
		return 0
	}
	sep := paramEnd(data, start, ';')
	if sep <= 0 {
		return sep
	}
	if sep == start {
		return 0
	}
	end := paramEnd(data, sep+1, 'R')
	if end <= 0 {
		return end
	}
	if !keepKey && string(bytes.TrimLeft(data[start:sep], "0")) == "1" {
		return cursorLength(bytes.TrimLeft(data[sep+1:end], "0"), end+1)
	}
	return end + 1
}

func paramEnd(data []byte, start int, final byte) int {
	for i := start; i < min(len(data), MaxPrefix); i++ {
		if data[i] == final {
			return i
		}
		if data[i] < '0' || data[i] > '9' {
			return 0
		}
	}
	if len(data) >= MaxPrefix {
		return 0
	}
	return -1
}

func cursorLength(column []byte, size int) int {
	if len(column) == 1 && column[0] >= '2' && column[0] <= '8' {
		return 0
	}
	return size
}

// LongReply identifies complete private reports that exceed UV's
// 32-parameter decoder. The remaining bytes would become keystrokes.
func LongReply(data []byte) int {
	if len(data) < 32 {
		return 0
	}
	n := report(data)
	if n > 0 && bytes.Count(data[:n], []byte{';'}) >= 32 {
		return n
	}
	return 0
}
