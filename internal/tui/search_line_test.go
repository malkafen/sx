package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSearchLineCompletionAfterError(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.groups = []string{"prod"}
	m.search(true)
	m.filter.SetValue("user@example.com @vpn +prod @other +pr")
	if cmd, done := m.searchKey(tea.KeyMsg{Type: tea.KeyTab}); !done || cmd != nil {
		t.Fatalf("Tab handled %v, command %v", done, cmd != nil)
	}
	const want = "user@example.com @vpn +prod @other +prod "
	if got := m.filter.Value(); got != want {
		t.Fatalf("completion %q, want %q", got, want)
	}
}

func TestSearchLineErrorKeepsInput(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.search(true)
	const line = "user@example.com @vpn +prod @other"
	m.filter.SetValue(line)
	cmd, done := m.searchKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !done || cmd != nil || !m.isErr || m.status != "use one @preset" {
		t.Fatalf("Enter handled %v, command %v, status %q", done, cmd != nil, m.status)
	}
	if !m.typing || m.filter.Value() != line || m.conn != nil || m.ov != nil || len(m.tabs) != 0 {
		t.Fatal("invalid input should stay editable without starting a connection")
	}
}
