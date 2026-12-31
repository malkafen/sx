package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestEnterAfterAbortedLogin(t *testing.T) {
	for _, tc := range []struct {
		name  string
		next  bool
		delay time.Duration
		block bool
	}{
		{"same burst", false, 0, true},
		{"later typing", false, 20 * time.Millisecond, false},
		{"new client", true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := new(connecting)
				m := &model{w: 80, h: 24, ov: c, conn: c}
				m.routeInput(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
				m.routeInput(tea.PasteStartMsg{})
				m.endConn(c)
				m.routeInput(tea.PasteMsg{Content: "more"})
				m.routeInput(tea.PasteEndMsg{})
				if tc.next {
					m.claimClient(2)
				}
				time.Sleep(tc.delay)
				enter := tea.KeyPressMsg{Code: tea.KeyEnter}
				if _, blocked := m.guardKey(enter); blocked != tc.block || !c.aborted {
					t.Fatal("wrong Enter destination after Ctrl+C")
				}
				if _, blocked := m.guardKey(enter); blocked {
					t.Fatal("second Enter lost")
				}
			})
		})
	}
}

func TestPromptLoginCancel(t *testing.T) {
	for _, ask := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := new(connecting)
			m := &model{conn: c, w: 80, h: 24}
			if ask {
				p := newPrompt("login", "password", true)
				m.ov = p
				m.cancelAsk(c, p)
				m.endConn(c)
			} else {
				m.finishLoginUnlock(c, nil, errCancelled)
			}
			if _, blocked := m.guardKey(tea.KeyPressMsg{Code: tea.KeyEnter}); !blocked {
				t.Errorf("trailing Enter escaped login prompt, ask=%v", ask)
			}
		})
	}
}

func TestKeypadEnterAfterCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := new(connecting)
		m := &model{conn: c, w: 80, h: 24}
		p := newPrompt("login", "password", true)
		m.ov = p
		m.cancelAsk(c, p)
		enter := tea.KeyPressMsg{Code: tea.KeyKpEnter}
		if _, blocked := m.guardKey(enter); !blocked || !c.aborted {
			t.Fatal("keypad Enter after cancel reached the list")
		}
		if _, blocked := m.guardKey(enter); blocked {
			t.Fatal("second keypad Enter lost")
		}
	})
}
