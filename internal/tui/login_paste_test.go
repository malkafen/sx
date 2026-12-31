package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

func TestLoginDuringPaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, complete := range []bool{false, true} {
			c := &connecting{s: &app.Session{}}
			m := &model{conn: c, ov: c, w: 80, h: 24}
			s := newScreen(80, 24)
			defer s.close()
			var received strings.Builder
			s.connect(&received)
			c.update(m, tea.KeyPressMsg{Text: "first"})
			m.routeInput(tea.PasteStartMsg{})
			if complete {
				m.routeInput(tea.PasteMsg{Content: "second"})
			}
			m.endConn(c)
			m.replayTypeAhead(c, s)
			if !complete {
				m.routeInput(tea.PasteMsg{Content: "second"})
			}
			m.routeInput(tea.PasteEndMsg{})
			s.key(tea.KeyPressMsg{Code: tea.KeyEnter})
			synctest.Wait()
			want := "\r"
			if complete {
				want = "firstsecond\r"
			}
			if received.String() != want {
				t.Errorf("complete %t: Enter submitted the wrong line", complete)
			}
		}
	})
}

func TestLoginDuringFirstPaste(t *testing.T) {
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c, w: 80, h: 24}
	m.routeInput(tea.PasteStartMsg{})
	checkLoginReplay(t, m, "")
	m.routeInput(tea.PasteMsg{Content: "second"})
	m.routeInput(tea.PasteEndMsg{})
	checkStatus(t, m, "login completed during paste, queued input skipped", true)
}
