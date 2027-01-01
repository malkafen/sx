package tui

import (
	"encoding/hex"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A legacy Alt key and plain text in the same read can look like an
// incomplete control string. Never interpret a reply payload as input.
func (m *model) legacyText(raw uv.UnknownEvent) tea.Cmd {
	data := string(raw)
	if encoded, ok := strings.CutPrefix(data, replyKeyPrefix); ok {
		keys, err := hex.DecodeString(encoded)
		if err != nil || len(keys) == 0 || !replyKey(keys[0]) {
			return nil
		}
		return m.legacyKeys(keys)
	}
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
	return m.legacyKeys([]byte(data))
}

func (m *model) legacyKeys(buf []byte) tea.Cmd {
	// Validate before dispatch, without retaining a key object for each
	// character in an arbitrarily long run.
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
	for n := min(2, len(data)); len(data) > 0; n = len(data) {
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

// Only recover bytes UV still held at the boundary. If the timeout
// already delivered the keys as an UnknownEvent, the PM stands alone.
func legacyData(msg tea.Msg) (string, bool) {
	switch e := msg.(type) {
	case uv.UnknownEvent:
		return string(e), true
	case uv.UnknownSs3Event:
		return string(e), true
	case uv.UnknownDcsEvent:
		return strings.CutSuffix(string(e), altBoundary)
	case uv.UnknownPmEvent:
		return strings.CutSuffix(string(e), altBoundary)
	case uv.UnknownSosEvent:
		return strings.CutSuffix(string(e), altBoundary)
	case uv.UnknownApcEvent:
		return strings.CutSuffix(string(e), altBoundary)
	case uv.UnknownOscEvent:
		return strings.CutSuffix(string(e), altBoundary)
	}
	return "", false
}
