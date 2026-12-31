package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestTypeAheadByteLimit(t *testing.T) {
	m := &model{}
	c := &connecting{s: &app.Session{}}
	paste := tea.PasteMsg{Content: strings.Repeat("x", (typeAheadLimit-4)/2)}
	c.update(m, paste)
	c.update(m, paste)
	c.update(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
	c.update(m, tea.PasteMsg{Content: "abcd"})
	checkStatus(t, m, "pane input full, paste skipped", true)
	if len(c.typed) != 3 || c.typedBytes != typeAheadLimit-3 {
		t.Fatal("overflowing paste changed the queue")
	}
	c.update(m, tea.KeyPressMsg{Code: '界', Text: "界"})
	c.update(m, tea.KeyPressMsg{Code: 'b', Text: "b"})
	checkStatus(t, m, "pane input full, key skipped", true)
	if c.typedBytes != typeAheadLimit || len(c.typed) != 3 || c.typed[2].(tea.KeyPressMsg).Text != "a界" {
		t.Fatal("merged text did not respect the byte limit")
	}
	c.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(c.typed) != 4 {
		t.Fatal("byte limit blocked Enter")
	}
}

func TestTypeAheadEventLimitAndAbort(t *testing.T) {
	m := &model{}
	c := &connecting{s: &app.Session{}}
	c.update(m, tea.PasteMsg{Content: "first"})
	for range 254 {
		c.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	for _, k := range "ab" {
		c.update(m, tea.KeyPressMsg{Code: k, Text: string(k)})
	}
	c.update(m, tea.PasteMsg{Content: "last"})
	checkStatus(t, m, "pane input full, paste skipped", true)
	if len(c.typed) != 256 || c.typedBytes != len("firstab") {
		t.Fatal("event limit lost merged text or admitted a paste")
	}
	c.update(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	c.update(m, tea.PasteMsg{Content: "late"})
	if !c.aborted || c.typed != nil || c.typedBytes != 0 {
		t.Fatal("cancelled login retained input")
	}
}

func TestTypeAheadReplayReleasesInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{}
		c := &connecting{s: &app.Session{}}
		s := newScreen(8, 2)
		defer s.close()
		writeScreen(t, s, ansi.SetModeBracketedPaste)
		var in strings.Builder
		s.connect(&in)
		c.update(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		c.update(m, tea.PasteMsg{Content: "ignored"})
		c.update(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
		c.update(m, tea.PasteMsg{Content: "界\n"})
		c.update(m, tea.KeyPressMsg{Code: 'j', Text: "j", Mod: tea.ModAlt})
		c.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m.replayTypeAhead(c, s)
		if c.typed != nil || c.typedBytes != 0 {
			t.Fatal("pane retained replayed input")
		}
		m.replayTypeAhead(c, s)
		synctest.Wait()
		want := "a" + ansi.BracketedPasteStart + "界\n" + ansi.BracketedPasteEnd + "\x1bj\r"
		if in.String() != want {
			t.Fatal("unexpected replay order, framing or repetition")
		}
	})
}

func TestTypeAheadReplayFullPane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{}
		c := &connecting{s: &app.Session{}}
		s := newScreen(8, 2)
		defer s.close()
		for range cap(s.q) - 1 {
			s.q <- []byte("x")
		}
		c.update(m, tea.PasteMsg{Content: "paste"})
		m.replayTypeAhead(c, s)
		synctest.Wait()
		checkStatus(t, m, "pane input full, paste skipped", true)
		if len(s.q) != cap(s.q)-1 || c.typed != nil || c.typedBytes != 0 {
			t.Fatal("rejected paste was partially sent or retained")
		}
	})
}
