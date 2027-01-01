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
	// Validate before dispatch, without retaining a key object for each
	// character in an arbitrarily long run.
	buf := []byte(data)
	if !walkLegacyKeys(buf, nil) {
		return nil
	}
	var cmds []tea.Cmd
	walkLegacyKeys(buf, func(k tea.KeyPressMsg) {
		if cmd := m.routeInput(k); cmd != nil {
			cmds = append(cmds, cmd)
		}
	})
	return tea.Sequence(cmds...)
}

func walkLegacyKeys(data []byte, send func(tea.KeyPressMsg)) bool {
	var d uv.EventDecoder
	for n := 2; len(data) > 0; n = len(data) {
		size, event := d.Decode(data[:n])
		key, ok := event.(uv.KeyPressEvent)
		if !ok || size == 0 {
			return false
		}
		if send != nil {
			send(tea.KeyPressMsg(key))
		}
		data = data[size:]
	}
	return true
}

func legacyIntro(data string) bool {
	return len(data) >= 2 && len(data) <= legacyLimit(data[1]) && data[0] == '\x1b' &&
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
