package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestLoginTypeAhead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		var in strings.Builder
		s.connect(&in)
		c := &connecting{s: &app.Session{}}
		text := strings.Repeat("aBC DEF 界", 125)
		for _, r := range text {
			c.typeAhead(decodeKey(t, string(r)))
		}
		c.typeAhead(tea.KeyPressMsg{Code: 'j', Text: "j", Mod: tea.ModAlt})
		c.typeAhead(tea.KeyPressMsg{Code: tea.KeyEnter})
		for _, msg := range c.typed {
			s.key(msg)
		}
		synctest.Wait()
		if got := in.String(); got != text+"\x1bj\r" {
			t.Errorf("got %d bytes, want %d", len(got), len(text)+3)
		}
	})
}

func TestBlockedPanePaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		writeScreen(t, s, ansi.SetModeBracketedPaste)
		text := strings.Repeat("x", 5<<20)
		s.key(tea.PasteMsg{Content: text})
		s.send("!")
		synctest.Wait()
		var in strings.Builder
		s.connect(&in)
		synctest.Wait()
		want := ansi.BracketedPasteStart + text + ansi.BracketedPasteEnd + "!"
		if got := in.String(); got != want {
			t.Errorf("got %d bytes, want %d", len(got), len(want))
		}
	})
}

func TestPaneRejectsPartialPaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		writeScreen(t, s, ansi.SetModeBracketedPaste)
		for range cap(s.q) - 1 {
			s.q <- []byte("a")
		}
		if s.key(tea.PasteMsg{Content: strings.Repeat("x", inputBlock)}) {
			t.Fatal("paste accepted with only one slot")
		}
		synctest.Wait()
		if len(s.q) != cap(s.q)-1 {
			t.Fatal("partial paste queued")
		}
	})
}
