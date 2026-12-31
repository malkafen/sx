package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSearchLineCompletionAfterError(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.groups = []string{"prod"}
	m.search(true)
	m.filter.SetValue("user@example.com @vpn +prod @other +pr")
	if cmd, done := m.searchKey(tea.KeyPressMsg{Code: tea.KeyTab}); !done || cmd != nil {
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
	cmd, done := m.searchKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !done || cmd != nil || !m.isErr || m.status != "use one @preset" {
		t.Fatalf("Enter handled %v, command %v, status %q", done, cmd != nil, m.status)
	}
	if !m.typing || m.filter.Value() != line || m.conn != nil || m.ov != nil || len(m.tabs) != 0 {
		t.Fatal("invalid input should stay editable without starting a connection")
	}
}

func TestSearchLinePickerRetry(t *testing.T) {
	m, mk := guestModel(t)
	t.Cleanup(m.shutdown)
	tb := mk("first", "app1")
	t.Cleanup(func() { m.dropTab(tb) })
	m.pick(tb, true)
	pick := m.picking
	m.search(true)
	for _, line := range []string{"", "user@example.com @vpn @other"} {
		m.retype = "old"
		m.filter.SetValue(line)
		if m.enter() != nil || m.retype != "" || m.picking != pick {
			t.Fatalf("%q: lost picker or kept stale input", line)
		}
	}
	checkStatus(t, m, "use one @preset", true)

	const line = "user@example.com  -nweb -p 2222 -- echo -n @literal"
	m.filter.SetValue(line)
	if m.enter() == nil || m.conn == nil || m.conn.s == nil || m.picking != nil {
		t.Fatalf("connection did not start: %s", m.status)
	}
	checkPickedAddress(t, m, tb, line)
}

func checkPickedAddress(t *testing.T, m *model, tb *tab, line string) {
	t.Helper()
	checkStatus(t, m, "", false)
	if m.batch == nil || !m.batch.wide || m.batch.t != tb {
		t.Fatal("connection did not use the requested split")
	}
	if m.retype != line || m.filter.Value() != "" || m.typing {
		t.Fatalf("retry %q, filter %q, typing %v", m.retype, m.filter.Value(), m.typing)
	}
	r := m.conn.s.Retry()
	if r.Target != "user@example.com" || r.Name != "web" {
		t.Fatalf("target %q, name %q", r.Target, r.Name)
	}
	if !slices.Equal(r.Args, []string{"-p", "2222", "--", "echo", "-n", "@literal"}) {
		t.Fatalf("SSH arguments %q", r.Args)
	}
}

func TestSearchLineCompletionBoundaries(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.groups = []string{"db", "prod", "web"}
	m.presets = []string{"vpn"}
	m.search(true)
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	for _, line := range []string{"", " +", "   +pr", "web +pr ", "web abc", "web\u00a0+pr"} {
		m.filter.SetValue(line)
		if _, done := m.searchKey(tab); done {
			t.Errorf("Tab consumed for %q", line)
		}
	}
	for _, tc := range []struct{ line, want string }{
		{"  web   @", "  web   @vpn "},
		{"web  +pr", "web  +prod "},
		{"web\t+pr", "web +prod "},
		{"web --flag +pr", "web --flag +prod "},
		{"web +db,web,pr", "web +db,web,prod "},
	} {
		m.filter.SetValue(tc.line)
		if _, done := m.searchKey(tab); !done || m.filter.Value() != tc.want {
			t.Errorf("%q completed to %q, want %q", tc.line, m.filter.Value(), tc.want)
		}
	}
}
