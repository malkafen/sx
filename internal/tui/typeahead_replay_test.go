package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestTypeAheadReplayRejectsWholeCommand(t *testing.T) {
	text := tea.KeyPressMsg{Code: 'a', Text: strings.Repeat("a", 256)}
	paste := tea.PasteMsg{Content: "b"}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	for _, tc := range []struct {
		name  string
		free  int
		input []tea.Msg
	}{
		{"full", 0, []tea.Msg{text}},
		{"in flight", 1, []tea.Msg{text}},
		{"enter", 2, []tea.Msg{text, enter}},
		{"paste before enter", 2, []tea.Msg{text, paste, enter}},
		{"paste after text", 3, []tea.Msg{text, paste, enter}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newScreen(8, 2)
				defer s.close()
				for range cap(s.q) - tc.free {
					s.q <- []byte("x")
				}
				m := &model{}
				c := &connecting{s: &app.Session{}}
				for _, msg := range tc.input {
					c.update(m, msg)
				}
				m.replayTypeAhead(c, s)
				synctest.Wait()
				checkStatus(t, m, "pane input full, queued input skipped", true)
				if len(s.q) != cap(s.q)-tc.free || c.typed != nil || c.typedBytes != 0 {
					t.Fatal("rejected input was partially sent or retained")
				}
			})
		})
	}
}

func TestTypeAheadReplayBlockBoundary(t *testing.T) {
	alt := strings.Repeat("a", inputBlock)
	paste := strings.Repeat("b", inputBlock-1)
	for _, free := range []int{6, 7} {
		synctest.Test(t, func(t *testing.T) {
			s := newScreen(8, 2)
			defer s.close()
			writeScreen(t, s, ansi.SetModeBracketedPaste)
			for range cap(s.q) - free {
				s.q <- nil
			}
			m := &model{}
			c := &connecting{s: &app.Session{}}
			c.update(m, tea.KeyPressMsg{Code: 'a', Text: alt, Mod: tea.ModAlt})
			c.update(m, tea.KeyPressMsg{Code: tea.KeyUp})
			c.update(m, tea.PasteMsg{Content: paste})
			c.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			m.replayTypeAhead(c, s)
			synctest.Wait()
			if free == 6 {
				checkStatus(t, m, "pane input full, queued input skipped", true)
				if len(s.q) != cap(s.q)-free {
					t.Fatal("sent input without space for the in-flight block")
				}
				return
			}
			checkStatus(t, m, "", false)
			var got strings.Builder
			for len(s.q) > 0 {
				got.Write(<-s.q)
			}
			want := "\x1b" + alt + "\x1b[A" + ansi.BracketedPasteStart + paste + ansi.BracketedPasteEnd + "\r"
			if got.String() != want {
				t.Fatal("replay lost or reordered input at the block boundary")
			}
		})
	}
}

func TestTypeAheadReplayAfterOverflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		m := &model{}
		c := &connecting{s: &app.Session{}}
		c.update(m, tea.KeyPressMsg{Code: 'a', Text: "a"})
		c.update(m, tea.PasteMsg{Content: strings.Repeat("b", typeAheadLimit)})
		c.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m.replayTypeAhead(c, s)
		synctest.Wait()
		checkStatus(t, m, "pane input full, queued input skipped", true)
		if len(s.q) != 0 || c.typed != nil || c.typedBytes != 0 || c.typedErr != "" {
			t.Fatal("incomplete command was sent or retained")
		}
	})
}
