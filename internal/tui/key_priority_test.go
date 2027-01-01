package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestEmptyListKeys(t *testing.T) {
	m, _ := guestModel(t)
	for _, op := range []string{"d", "y"} {
		m.key(digitKey(op))
		if m.pending != op {
			t.Fatalf("%s did not arm the operator", op)
		}
		if cmd := m.key(digitKey(op)); cmd != nil || m.ov != nil || m.pending != "" {
			t.Fatalf("%s%s acted on an empty list", op, op)
		}
	}
	for _, k := range []tea.KeyPressMsg{
		tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl},
	} {
		if cmd := m.key(k); cmd != nil || m.ov != nil || m.pending != "" {
			t.Fatalf("%s acted on an empty list", k)
		}
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.tenant != "global" || m.status != "tenant global" {
		t.Fatalf("shift+tab: %s, %q", m.tenant, m.status)
	}
	m.key(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if u, ok := m.ov.(*menu); !ok || u.ttl != "tools" {
		t.Fatalf("ctrl+x: %T", m.ov)
	}
}

func TestSearchOverlayAndPickPriority(t *testing.T) {
	m, mk := guestModel(t)
	tab := mk("web", "app1")
	m.switchTab(m.tabIndex(tab))
	m.pick(tab, true)
	if err := app.AddHost(m.tenant, config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m.reload("web")
	m.update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m.update(digitKey("/user@web"))
	m.update(tea.KeyPressMsg{Code: tea.KeyF1})
	if _, ok := m.ov.(*text); !ok || !m.typing {
		t.Fatal("F1 did not open help over search")
	}
	m.update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.prefix {
		t.Fatal("prefix escaped the help overlay")
	}
	m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.ov != nil || !m.typing || m.filter.Value() != "user@web" {
		t.Fatal("Enter should close only help")
	}
	m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.typing || m.filter.Value() != "user@web" || m.conn != nil || !m.isMarked("web") {
		t.Fatal("Enter with marks should leave search without connecting")
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEsc}
	m.update(esc)
	if m.filter.Value() != "" || !m.isMarked("web") || m.picking == nil {
		t.Fatal("first Esc should clear only the filter")
	}
	m.update(esc)
	if len(m.marked) != 0 || m.picking == nil {
		t.Fatal("second Esc should clear only the marks")
	}
	m.update(esc)
	if m.picking != nil || m.tab() != tab {
		t.Fatal("third Esc should return to the original tab")
	}
}

func TestPrefixOnHostList(t *testing.T) {
	m, _ := guestModel(t)
	for _, tc := range []struct{ key, status string }{
		{"%", "split a session tab: open a host first"},
		{",", "the host list cannot be renamed"},
		{"d", "no detach: detach: false in config.yaml"},
		{"!", "no key " + m.prefixKey().Label() + " ! · " + m.prefixHint() + " ? help"},
		{"x", ""}, {"&", ""},
	} {
		m.status = ""
		m.key(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		cmd := m.key(digitKey(tc.key))
		if cmd != nil || m.prefix || m.ov != nil || m.status != tc.status || m.pending != "" {
			t.Fatalf("prefix %s: overlay %T, status %q, pending %q", tc.key, m.ov, m.status, m.pending)
		}
	}
	m.setStatus("ready", false)
	m.prefixCmd(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.status != "ready" {
		t.Fatalf("prefix Esc: %q", m.status)
	}
	m.update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	m.update(digitKey("w"))
	if u, ok := m.ov.(*menu); !ok || u.ttl != "tabs" {
		t.Fatalf("prefix w: %T", m.ov)
	}
	m.update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.ov != nil {
		t.Fatal("Esc did not close the tabs menu")
	}
	m.update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	m.update(digitKey("t"))
	if u, ok := m.ov.(*menu); !ok || u.ttl != "tenants" {
		t.Fatalf("prefix t: %T", m.ov)
	}
}

func TestPrefixTabAndPanePriority(t *testing.T) {
	m, mk := guestModel(t)
	first, second := mk("web", "app1"), mk("db", "app1")
	m.switchTab(m.tabIndex(first))
	m.prefixCmd(digitKey("l"))
	if m.tab() != second {
		t.Fatal("right should advance from a single pane")
	}
	m.prefixCmd(digitKey("h"))
	if m.tab() != first {
		t.Fatal("left should go back one tab")
	}
	left := first.focus
	right := mkSession(t, "cache", "app1")
	first.split(left, right, true)
	first.focus = left
	m.relayout(first)
	m.prefixCmd(digitKey("l"))
	if m.tab() != first || first.focus != right {
		t.Fatal("right should select the adjacent pane")
	}
	m.prefixCmd(digitKey("z"))
	m.prefixCmd(digitKey("l"))
	if m.tab() != second || !first.zoom {
		t.Fatal("right in a zoomed pane should advance to the next tab")
	}
	m.prefixCmd(digitKey("&"))
	if c, ok := m.ov.(*confirm); !ok || c.text[0] != "Close tab db and its session? [y/N]" {
		t.Fatalf("single session: %#v", m.ov)
	}
	m.update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.switchTab(m.tabIndex(first))
	m.prefixCmd(digitKey("&"))
	if c, ok := m.ov.(*confirm); !ok || c.text[0] != "Close tab web and its 2 sessions? [y/N]" {
		t.Fatalf("split tab: %#v", m.ov)
	}
	m.update(digitKey("y"))
	if m.ov != nil || !left.closing || !right.closing || second.focus.closing {
		t.Fatal("confirmation should close only the panes in the selected tab")
	}
}

func TestPrefixCloseFinishedPane(t *testing.T) {
	m, mk := guestModel(t)
	tab := mk("web", "app1")
	m.switchTab(m.tabIndex(tab))
	tab.focus.done = true
	m.prefixCmd(digitKey("x"))
	if m.ov != nil || len(m.tabs) != 0 {
		t.Fatal("closing a finished pane should skip confirmation")
	}
}

func TestCloseSessionPrompts(t *testing.T) {
	m, mk := guestModel(t)
	tab := mk("local", m.tenant)
	m.switchTab(m.tabIndex(tab))
	check := func(want string) {
		t.Helper()
		if c, ok := m.ov.(*confirm); !ok || c.text[0] != want+" [y/N]" {
			t.Errorf("expected %q, got %#v", want, m.ov)
		}
		m.update(tea.KeyPressMsg{Code: tea.KeyEsc})
		if m.ov != nil || tab.focus.closing {
			t.Fatal("cancel did not leave the shell running")
		}
	}

	m.prefixCmd(digitKey("x"))
	check("Close tab local and its session?")
	m.quit()
	check("1 session is open. Close and quit?")
	other := mkSession(t, "other", m.tenant)
	tab.split(tab.focus, other, true)
	m.quit()
	check("2 sessions are open. Close and quit?")

	remote := prepared(t, app.Request{Tenant: m.tenant, Target: "user@example.com"})
	t.Cleanup(remote.scr.close)
	other.s = remote.s
	m.prefixCmd(digitKey("&"))
	check("Close tab local and its 2 sessions?")
	m.quit()
	check("2 sessions are open. Close and quit?")
	tab.focus = other
	m.prefixCmd(digitKey("x"))
	check("Close pane user@example.com and its ssh session?")
	tab.own()[0].done = true
	m.quit()
	check("1 ssh session is open. Close and quit?")
}
