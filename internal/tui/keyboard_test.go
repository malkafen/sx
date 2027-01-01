package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func digitKey(s string) tea.KeyPressMsg {
	k := tea.KeyPressMsg{Text: s}
	if s == " " {
		k.Code = tea.KeySpace
	}
	return k
}

func decodeKey(t *testing.T, raw string) tea.KeyPressMsg {
	t.Helper()
	var d uv.EventDecoder
	n, event := d.Decode([]byte(raw))
	k, ok := event.(uv.KeyPressEvent)
	if !ok || n != len(raw) {
		t.Fatalf("decode %q: %T, %d bytes", raw, event, n)
	}
	return tea.KeyPressMsg(k)
}

func TestDecodedKeyboardBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 2)
		defer s.close()
		var input strings.Builder
		s.connect(&input)
		for _, tc := range []struct{ raw, want string }{
			{"\x1bA", "\x1bA"}, {"\x1ba", "\x1ba"}, {"\x1b!", "\x1b!"},
			{"\x1b[97;4u", "\x1bA"}, {"\x1b[27;4;65~", "\x1bA"},
			{"\x1b[64;5u", "\x00"}, {"\x1b[32;5u", "\x00"}, {"\x1b[1094::119;5u", "\x17"},
			{"\x1b[1;5A", "\x1b[1;5A"}, {"\x1b[1;2D", "\x1b[1;2D"},
		} {
			k := decodeKey(t, tc.raw)
			s.key(k)
			synctest.Wait()
			if input.String() != tc.want {
				t.Errorf("%q (%#v): sent %q, want %q", tc.raw, k, input.String(), tc.want)
			}
			input.Reset()
		}
	})
}

func TestControlSpacePrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		m.pfx.Key = "ctrl+@"
		m.pfx.Byte = 0
		var input strings.Builder
		p.scr.connect(&input)
		for _, raw := range []string{"\x00", "\x1b[32;5u", "\x1b[64;5u"} {
			k := decodeKey(t, raw)
			m.Update(k)
			m.Update(tea.KeyReleaseMsg(k))
			if !m.prefix {
				t.Fatalf("lost prefix %q", raw)
			}
			m.Update(k)
			synctest.Wait()
			if m.prefix || input.String() != "\x00" {
				t.Fatalf("double prefix %q: %q", raw, input.String())
			}
			input.Reset()
		}
	})
}

func TestCyrillicControlReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		var input strings.Builder
		p.scr.connect(&input)
		for _, raw := range []string{"\x1b[1080;5u", "\x1b[1080::98;5u", "\x1b[98;5u", "\x02"} {
			m.Update(decodeKey(t, raw))
			m.Update(digitKey("9"))
			synctest.Wait()
			if input.Len() != 0 || m.status != "no tab 9" {
				t.Errorf("%q: input %q, status %q", raw, input.String(), m.status)
			}
			m.setStatus("", false)
			input.Reset()
		}
		for _, tc := range []struct{ raw, want string }{
			{"\x1b[1094;5u", "\x17"},
			{"\x1b[1080::119;5u", "\x17"},
			{"и", "и"},
		} {
			m.Update(decodeKey(t, tc.raw))
			synctest.Wait()
			if input.String() != tc.want {
				t.Errorf("%q: input %q, want %q", tc.raw, input.String(), tc.want)
			}
			input.Reset()
		}
	})
}

func TestCyrillicControlInList(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(decodeKey(t, "\x1b[1092;5u"))
	f, ok := m.ov.(*hostForm)
	if !ok {
		t.Fatalf("Ctrl+A opened %T", m.ov)
	}
	m.Update(decodeKey(t, "ф"))
	if got := f.in[fName].Value(); got != "ф" {
		t.Errorf("name field: %q", got)
	}
}
