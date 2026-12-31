package tui

import (
	"testing"
	"testing/synctest"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type messageWindow struct {
	text
	received []tea.Msg
}

func (w *messageWindow) update(m *model, msg tea.Msg) tea.Cmd {
	w.received = append(w.received, msg)
	return func() tea.Msg { return msg }
}

func TestUpdateHandledMessages(t *testing.T) {
	w := &messageWindow{}
	m := &model{ov: w}
	stale := &connecting{}
	applied := 0
	if _, cmd := m.update(tea.BlurMsg{}); !m.blurred || cmd != nil {
		t.Fatal("blur was not handled by the model")
	}
	for _, msg := range []tea.Msg{
		tea.FocusMsg{}, tea.WindowSizeMsg{Width: 1, Height: 1},
		tea.MouseMsg{}, holdTickMsg{}, tmuxMsg{via: "test"},
		paneOutputMsg{p: &pane{t: &tab{}}},
		connEventMsg{c: stale}, connTickMsg{c: stale}, dragTickMsg{}, shareTickMsg{},
		copiedMsg{n: 3, label: "web"},
		applyMsg(func(*model) tea.Cmd { applied++; return nil }),
	} {
		next, cmd := m.update(msg)
		if next != m || cmd != nil || len(w.received) != 0 {
			t.Fatalf("%T reached the window or returned a command", msg)
		}
	}
	if m.blurred || m.via != "test" {
		t.Fatalf("blurred %v, tmux route %q", m.blurred, m.via)
	}
	if applied != 1 {
		t.Fatalf("applied %d times", applied)
	}
	checkStatus(t, m, "copied 3 characters from web", false)
}

func TestUpdateApplyResult(t *testing.T) {
	w := &messageWindow{}
	m := &model{ov: w}
	calls := 0
	op := applyMsg(func(got *model) tea.Cmd {
		if got != m {
			t.Fatal("applied to another model")
		}
		calls++
		return func() tea.Msg { return "result" }
	})
	next, cmd := m.update(op)
	if next != m || cmd == nil || cmd() != "result" || calls != 1 || len(w.received) != 0 {
		t.Fatalf("unexpected apply result after %d calls", calls)
	}
}

func TestUpdateOtherMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &messageWindow{}
		m := &model{ov: w, filter: textinput.New()}
		m.filter.Focus()
		msg := textinput.Blink()
		next, cmd := m.update(msg)
		if next != m || cmd == nil || cmd() != msg || len(w.received) != 1 || w.received[0] != msg {
			t.Fatal("window did not receive the message")
		}
		m.ov = nil
		next, cmd = m.update(msg)
		if next != m || cmd == nil || len(w.received) != 1 {
			t.Fatal("filter did not receive the message")
		}
		before := m.filter.Cursor.Blink
		m.update(cmd())
		if m.filter.Cursor.Blink == before {
			t.Fatal("filter cursor did not blink")
		}
	})
}
