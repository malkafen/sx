package tui

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A legacy Alt key and plain text in the same read can look like an
// incomplete control string. Never interpret a reply payload as input.
func (m *model) legacyText(raw uv.UnknownEvent) tea.Cmd {
	data := string(raw)
	if strings.IndexByte(data, 0xff) >= 0 {
		data = unquoteControl.Replace(data)
	}
	if !legacyIntro(data) {
		return nil
	}
	// A typed interrupt can share the read with the legacy Alt key.
	prefix, _, interrupt := strings.Cut(data, "\x03")
	if !legacyTyping(prefix) {
		if interrupt {
			return m.routeInput(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		}
		return nil
	}
	var d uv.EventDecoder
	var keys []tea.KeyPressMsg
	for len(data) > 0 {
		n := len(data)
		if len(keys) == 0 {
			n = 2
		}
		size, event := d.Decode([]byte(data[:n]))
		key, ok := event.(uv.KeyPressEvent)
		if !ok || size == 0 {
			return nil
		}
		keys = append(keys, tea.KeyPressMsg(key))
		data = data[size:]
	}
	var cmds []tea.Cmd
	for _, key := range keys {
		cmds = append(cmds, m.routeInput(key))
	}
	return tea.Sequence(cmds...)
}

func legacyIntro(data string) bool {
	return len(data) >= 2 && len(data) <= maxLegacyInput && data[0] == '\x1b' &&
		strings.ContainsRune("]PX^_O", rune(data[1])) && utf8.ValidString(data) &&
		!strings.ContainsAny(data[2:], "\x1b\x07\x18\x1a\u009c")
}

func legacyTyping(data string) bool {
	if !legacyIntro(data) {
		return false
	}
	text := data[2:]
	if strings.ContainsAny(text, "\x03\n") {
		return false
	}
	// Match the command before its parameters. Punctuation elsewhere
	// is ordinary typing, even when it occurs in the same read.
	switch data[1] {
	case ']':
		return !oscCommand(text)
	case 'P':
		cmd := strings.TrimLeft(text, "0123456789;")
		return !strings.HasPrefix(cmd, "!|") && !strings.HasPrefix(cmd, ">|") && !strings.HasPrefix(cmd, "+r") && !strings.HasPrefix(cmd, "$r")
	case '_':
		return !strings.HasPrefix(text, "G") || !strings.ContainsAny(text, "=;")
	}
	return true
}

func oscCommand(text string) bool {
	cmd, _, ok := strings.Cut(text, ";")
	return ok && cmd != "" && strings.TrimLeft(cmd, "0123456789") == ""
}

var unquoteControl = strings.NewReplacer("\xffs", "\x9c", "\xfff", "\xff")
