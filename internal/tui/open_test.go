package tui

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

func openLocalPane(t *testing.T, m *model, typed ...tea.KeyMsg) *pane {
	t.Helper()
	t.Setenv("SHELL", "/bin/cat")
	s, err := app.Prepare(app.Request{Tenant: m.tenant, Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(m.h-1, m.w); err != nil {
		t.Fatal(err)
	}
	c := &connecting{s: s, typed: typed}
	t.Cleanup(func() {
		s.Close()
		s.Finish()
		if p := m.paneOf(c); p != nil {
			p.scr.close()
		}
	})
	m.openPane(c)
	p := m.paneOf(c)
	if p == nil {
		t.Fatal("new session has no pane")
	}
	return p
}

func TestOpenPinnedGuest(t *testing.T) {
	m, mk := guestModel(t)
	here := mk("web", m.tenant)
	other := mk("db", m.tenant)
	m.switchTab(m.tabIndex(here))
	m.batch = &batch{n: 1, guestOf: here, pin: true}
	p := openLocalPane(t, m, digitKey("typed"), digitKey(" ahead"), tea.KeyMsg{Type: tea.KeyEnter})
	if m.tab() != here || here.focus != p || !here.isGuest(p) || m.guest != p {
		t.Fatal("new guest did not get focus in the requesting tab")
	}
	if !m.isPinned(p) || other.root.find(p) == nil || p.t != m.batch.t {
		t.Fatal("guest missing from another tab or its home tab")
	}
	eventually(t, "keys typed before login", func() bool {
		return strings.Contains(strings.Join(p.scr.Text(0).Lines, "\n"), "typed ahead")
	})
}

func TestOpenSplitWithoutFocus(t *testing.T) {
	m, mk := guestModel(t)
	tb := mk("web", m.tenant)
	first := tb.focus
	tb.focus = nil
	if cmd := m.sessionKey(tb, digitKey("q")); cmd != nil {
		t.Fatal("key without focus returned a command")
	}
	m.batch = &batch{n: 1, t: tb, wide: true}
	p := openLocalPane(t, m)
	if m.tab() != tb || tb.focus != p || len(tb.own()) != 2 || tb.root.a.p != first || tb.root.b.p != p {
		t.Fatal("split did not keep the existing pane and focus the new one")
	}
}

func TestFailedReconnectStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, mk := guestModel(t)
		tab := mk("web", m.tenant)
		m.switchTab(m.tabIndex(tab))
		p := tab.focus
		p.done = true
		p.s.Result.Code = 255
		s := &app.Session{Host: "web", Result: app.Result{Host: "web", Code: 255, LastLine: "Connection refused"}}
		const msg = "web: Connection refused"
		fail := func(redo *pane) {
			t.Helper()
			m.batch = &batch{n: 1, redo: redo}
			start := time.Now()
			_, cmd := m.Update(applyMsg(func(m *model) tea.Cmd {
				m.connStatus(s)
				return m.connEnded(&connecting{})
			}))
			if cmd == nil || !strings.Contains(m.tabBar(), msg) {
				t.Fatalf("missing failure or timer: %q", m.tabBar())
			}
			run(m, cmd)
			if time.Since(start) != statusTTL {
				t.Fatal("wrong status lifetime")
			}
		}
		fail(p)
		if strings.Contains(m.tabBar(), msg) || !strings.Contains(m.View(), "r reconnect") {
			t.Fatalf("expected only the pane hint after expiry: %q", m.View())
		}
		fail(nil)
		checkStatus(t, m, msg, true)
	})
}

func TestReplacePaneFromAnotherTab(t *testing.T) {
	m, mk := guestModel(t)
	home := mk("web", m.tenant)
	other := mk("db", m.tenant)
	old := home.focus
	old.done = true
	m.switchTab(m.tabIndex(other))
	m.batch = &batch{n: 1, redo: old}
	m.setStatus("ready", false)
	p := openLocalPane(t, m)
	if m.tab() != home || home.focus != p || p.t != home || m.status != "ready" {
		t.Fatalf("reconnect did not return to the home tab with its status: %q", m.status)
	}
	select {
	case <-old.gone:
	default:
		t.Fatal("old watcher still active")
	}
	if _, wake := old.scr.Wait(); wake != nil {
		t.Fatal("old screen still open")
	}
}

func TestConnEndedSkipsStalePanes(t *testing.T) {
	m, mk := guestModel(t)
	live := mk("web", m.tenant)
	closed := mk("db", m.tenant)
	removed := mkSession(t, "worker", m.tenant)
	removed.t, removed.done = live, true
	closed.focus.done = true
	m.dropTab(closed)
	m.batch = &batch{keep: true, n: 4, ok: 1, what: "restored 1 tab",
		queue: []*pane{live.focus, closed.focus, removed}}
	if cmd := m.connEnded(&connecting{}); cmd != nil || m.batch != nil || m.conn != nil {
		t.Fatal("started a reconnect for a live or removed pane")
	}
	if m.status != "restored 1 tab · 1 of 1 panes connected" || m.isErr || !m.brief {
		t.Fatalf("restore counted skipped panes: %q", m.status)
	}
}

func TestCloseRemovedPaneAndTab(t *testing.T) {
	m, mk := guestModel(t)
	tb := mk("web", m.tenant)
	p := tb.focus
	other := mk("db", m.tenant)
	m.switchTab(m.tabIndex(other))
	p.done = true
	m.closePane(p)
	m.setStatus("ready", false)
	if cmd := m.closePane(p); cmd != nil {
		t.Fatal("reported the same session twice")
	}
	m.dropTab(tb)
	if m.tab() != other || len(m.tabs) != 1 || m.status != "ready" {
		t.Fatal("repeated close changed the active tab or status")
	}
}
