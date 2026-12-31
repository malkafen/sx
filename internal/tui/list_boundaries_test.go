package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestListPageLimits(t *testing.T) {
	m := &model{h: 20, w: 100, shown: make([]app.HostView, 3), cur: 1}
	for _, tc := range []struct {
		key  tea.KeyType
		want int
	}{
		{tea.KeyPgDown, 2}, {tea.KeyDown, 2}, {tea.KeyPgUp, 0}, {tea.KeyUp, 0},
	} {
		m.listCommand(tea.KeyMsg{Type: tc.key})
		if m.cur != tc.want {
			t.Fatalf("%s: cursor %d, want %d", tc.key, m.cur, tc.want)
		}
	}
}

func TestListPendingOperator(t *testing.T) {
	m, _ := guestModel(t)
	t.Cleanup(m.shutdown)
	for _, key := range []tea.KeyType{tea.KeySpace, tea.KeyTab, tea.KeyShiftTab, tea.KeyEnter} {
		m.listCommand(digitKey("d"))
		if m.pending != "d" {
			t.Fatalf("operator missing before %s", key)
		}
		if cmd := m.listCommand(tea.KeyMsg{Type: key}); cmd != nil || m.pending != "" {
			t.Fatalf("%s: pending %q, command %v", key, m.pending, cmd != nil)
		}
	}
}

func listActionModel(t *testing.T) *model {
	t.Helper()
	m, _ := guestModel(t)
	t.Cleanup(m.shutdown)
	if err := app.AddHost(m.tenant, config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := m.reload("web"); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestListDeleteKeepsRegister(t *testing.T) {
	m := listActionModel(t)
	m.yank(config.Host{Name: "db", Host: "192.0.2.2"})
	m.listCommand(tea.KeyMsg{Type: tea.KeyCtrlD})
	m.ov.(*confirm).update(m, digitKey("y"))
	checkStatus(t, m, "deleted web", false)
	if m.ov != nil || m.selected() != nil {
		t.Fatal("deleted host or confirmation still present")
	}
	m.listCommand(digitKey("p"))
	if h := m.selected(); h == nil || h.Name != "db" || h.Host.Host != "192.0.2.2" {
		t.Fatalf("pasted host %+v", h)
	}
}

func TestListEditMissingHost(t *testing.T) {
	m := listActionModel(t)
	if err := app.RemoveHost(m.tenant, "web"); err != nil {
		t.Fatal(err)
	}
	if cmd := m.listCommand(tea.KeyMsg{Type: tea.KeyCtrlE}); cmd != nil || m.ov != nil || m.selected() != nil {
		t.Fatal("edit opened a form, returned a command or retained the missing host")
	}
	checkStatus(t, m, "host web no longer exists", true)
}
