package bracket

// ConsoleKey returns an equivalent xterm key report for four-byte Linux
// console and urxvt sequences. UV treats their final bytes as plain text,
// focus changes or CSI intermediates.
func ConsoleKey(src []byte) string {
	if len(src) < 4 {
		return ""
	}
	return consoleKeys[string(src[:4])]
}

var consoleKeys = map[string]string{
	"\x1b[[A": "\x1bOP",
	"\x1b[[B": "\x1bOQ",
	"\x1b[[C": "\x1bOR",
	"\x1b[[D": "\x1bOS",
	"\x1b[[E": "\x1b[15~",
	"\x1b[OA": "\x1b[1;2A",
	"\x1b[OB": "\x1b[1;2B",
	"\x1b[OC": "\x1b[1;2C",
	"\x1b[OD": "\x1b[1;2D",
	"\x1b[Oa": "\x1b[1;7A",
	"\x1b[Ob": "\x1b[1;7B",
	"\x1b[Oc": "\x1b[1;7C",
	"\x1b[Od": "\x1b[1;7D",
	"\x1b[7$": "\x1b[1;2H",
	"\x1b[8$": "\x1b[1;2F",
}

func consolePrefix(data []byte) bool {
	switch string(data) {
	case "\x1bO", "\x1b[[", "\x1b[O", "\x1b[7", "\x1b[8":
		return true
	}
	return false
}

// LegacyKey returns the unambiguous encoding and number of bytes
// consumed by a terminal key that UV cannot decode on its own.
func LegacyKey(data []byte) (string, int) {
	if len(data) >= 3 && data[0] == 0x1b && data[1] == '[' && (data[2] < 0x20 || data[2] >= 0x7f) {
		return "\x1b[91;3u", 2
	}
	if key := ConsoleKey(data); key != "" {
		return key, 4
	}
	return "", 0
}
