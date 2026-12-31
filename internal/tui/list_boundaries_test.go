package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestListPageLimits(t *testing.T) {
	m := &model{h: 20, w: 100, shown: make([]app.HostView, 3), cur: 1}
	for _, tc := range []struct {
		key  tea.KeyPressMsg
		want int
	}{
		{tea.KeyPressMsg{Code: tea.KeyPgDown}, 2}, {tea.KeyPressMsg{Code: tea.KeyDown}, 2}, {tea.KeyPressMsg{Code: tea.KeyPgUp}, 0}, {tea.KeyPressMsg{Code: tea.KeyUp}, 0},
	} {
		m.listCommand(tc.key)
		if m.cur != tc.want {
			t.Fatalf("%s: cursor %d, want %d", tc.key, m.cur, tc.want)
		}
	}
}

func TestListPendingOperator(t *testing.T) {
	m, _ := guestModel(t)
	t.Cleanup(m.shutdown)
	for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, tea.KeyPressMsg{Code: tea.KeyTab}, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, tea.KeyPressMsg{Code: tea.KeyEnter}} {
		m.listCommand(digitKey("d"))
		if m.pending != "d" {
			t.Fatalf("operator missing before %s", key)
		}
		if cmd := m.listCommand(key); cmd != nil || m.pending != "" {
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
	m.listCommand(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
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
	if cmd := m.listCommand(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}); cmd != nil || m.ov != nil || m.selected() != nil {
		t.Fatal("edit opened a form, returned a command or retained the missing host")
	}
	checkStatus(t, m, "host web no longer exists", true)
}
