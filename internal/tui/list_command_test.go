package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func withListSelection(t *testing.T, test func(*testing.T, *model, bool)) {
	t.Helper()
	for _, name := range []string{"empty", "selected"} {
		t.Run(name, func(t *testing.T) {
			m, _ := guestModel(t)
			if name == "selected" {
				h := config.Host{Name: "web", Host: "192.0.2.1", User: "deploy"}
				if err := app.AddHost(m.tenant, h); err != nil {
					t.Fatal(err)
				}
				m.reload("web")
			}
			test(t, m, name == "selected")
		})
	}
}

func TestListMovementCancelsOperator(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		m.h = 12
		start := 0
		if selected {
			m.shown = make([]app.HostView, 9)
			start = 4
		}
		for _, tc := range []struct {
			keys []tea.KeyPressMsg
			want int
		}{
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyUp}, digitKey("k"), tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}}, 3},
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyDown}, digitKey("j"), tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}}, 5},
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyPgUp}, tea.KeyPressMsg{Code: tea.KeyLeft}, digitKey("h")}, 1},
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyPgDown}, tea.KeyPressMsg{Code: tea.KeyRight}, digitKey("l")}, 7},
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyHome}, digitKey("g")}, 0},
			{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyEnd}, digitKey("G")}, 8},
			{[]tea.KeyPressMsg{digitKey("x")}, 4},
		} {
			for _, k := range tc.keys {
				m.cur = start
				m.listCommand(digitKey("d"))
				want := tc.want
				if !selected {
					want = 0
				}
				if cmd := m.listCommand(k); cmd != nil || m.cur != want || m.pending != "" || m.ov != nil || m.status != "" {
					t.Errorf("%s: cursor %d, want %d, pending %q, overlay %T, status %q", k, m.cur, want, m.pending, m.ov, m.status)
				}
			}
		}
	})
}

func TestListActionTitles(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		for _, tc := range []struct {
			k                tea.KeyPressMsg
			title            string
			needsHost, blink bool
		}{
			{tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}, "new host · app1", false, true},
			{tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, "edit web", true, true},
			{tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl}, "copy of web", true, true},
			{tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, "delete", true, false},
			{tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}, "password of web", true, true},
			{tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, "tenants", false, false},
			{tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}, "tools", false, false},
			{digitKey("?"), "keys", false, false},
			{tea.KeyPressMsg{Code: tea.KeyF1}, "keys", false, false},
		} {
			m.ov = nil
			m.listCommand(digitKey("y"))
			cmd := m.listCommand(tc.k)
			if m.pending != "" || m.status != "" || m.cur != 0 {
				t.Fatalf("%s: pending %q, status %q, cursor %d", tc.k, m.pending, m.status, m.cur)
			}
			if tc.needsHost && !selected {
				if m.ov != nil || cmd != nil {
					t.Errorf("%s acted without a host", tc.k)
				}
				continue
			}
			if m.ov == nil || m.ov.title() != tc.title || (cmd != nil) != tc.blink {
				t.Fatalf("%s: overlay %#v, command %v, want %q, command %v", tc.k, m.ov, cmd != nil, tc.title, tc.blink)
			}
		}
	})
}

func TestListOperatorTransitions(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		for _, op := range []string{"d", "y"} {
			m.listCommand(digitKey(op))
			if m.pending != op || m.yanked != nil || m.ov != nil {
				t.Fatalf("operator %s: pending %q, register %v, overlay %T", op, m.pending, m.yanked, m.ov)
			}
		}
		m.listCommand(digitKey("y"))
		if m.pending != "" || m.ov != nil || (m.yanked != nil) != selected {
			t.Fatalf("dyy: pending %q, register %v, overlay %T", m.pending, m.yanked, m.ov)
		}
		if selected {
			checkStatus(t, m, "yanked web: p pastes a copy", false)
			if m.yanked.Name != "web" || m.yanked.User != "deploy" {
				t.Fatalf("register %+v", m.yanked)
			}
		} else {
			checkStatus(t, m, "", false)
		}
		m.listCommand(digitKey("d"))
		m.listCommand(digitKey("d"))
		if m.pending != "" || (m.ov != nil) != selected {
			t.Fatalf("dd: pending %q, overlay %T", m.pending, m.ov)
		}
		if selected {
			c, ok := m.ov.(*confirm)
			if !ok || c.title() != "delete" || !slices.Equal(c.text, []string{"Delete host web (deploy@192.0.2.1)? [y/N]"}) {
				t.Fatalf("dd confirmation: %#v", m.ov)
			}
			m.update(digitKey("n"))
		}
		m.listCommand(digitKey("p"))
		if !selected {
			checkStatus(t, m, "nothing to paste: yy copies the selected host", true)
			return
		}
		checkStatus(t, m, "pasted web-2", false)
		if m.cur != 1 || m.selected().Name != "web-2" || m.yanked.Name != "web" {
			t.Fatalf("paste: cursor %d, hosts %v, register %+v", m.cur, m.shown, m.yanked)
		}
	})
}

func TestListSpaceAndMarkOrder(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		if !selected {
			m.listCommand(space)
			if m.cur != 0 || len(m.marked) != 0 || m.isMarked("web") {
				t.Fatal("space on empty list changed cursor or marks")
			}
			return
		}
		m.shown = append(m.shown, app.HostView{Host: config.Host{Name: "db"}}, app.HostView{Host: config.Host{Name: "cache"}})
		for i, name := range []string{"web", "db", "cache"} {
			m.listCommand(space)
			if !m.isMarked(name) || m.cur != min(i+1, 2) {
				t.Fatalf("space on %s: cursor %d, marks %v", name, m.cur, m.marked)
			}
		}
		m.cur = 1
		m.listCommand(space)
		if m.isMarked("db") || m.cur != 2 || !slices.Equal(m.marked, []string{"web", "cache"}) {
			t.Fatalf("unmark middle: cursor %d, marks %v", m.cur, m.marked)
		}
	})
}

func TestListTenantKeys(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		for _, tc := range []struct {
			key  tea.KeyPressMsg
			want string
		}{
			{tea.KeyPressMsg{Code: tea.KeyTab}, "app2"}, {tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "app1"},
			{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "global"}, {tea.KeyPressMsg{Code: tea.KeyTab}, "app1"},
		} {
			m.marked = []string{"web"}
			m.listCommand(tc.key)
			checkStatus(t, m, "tenant "+tc.want, false)
			if m.tenant != tc.want || config.CurrentTenant("") != tc.want || len(m.marked) != 0 || m.cur != 0 {
				t.Fatalf("tenant %q, cursor %d, marks %v", m.tenant, m.cur, m.marked)
			}
			if (m.selected() != nil) != (selected && tc.want == "app1") {
				t.Fatalf("tenant %s: shown %v", tc.want, m.shown)
			}
		}
	})
}

func TestListEscapeAndSearch(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		tb := &tab{tenant: m.tenant, root: &node{p: &pane{}}}
		m.insertTab(tb)
		m.switchTab(m.tabIndex(tb))
		m.pick(tb, true)
		m.listCommand(digitKey("/"))
		if !m.typing || !m.filter.Focused() {
			t.Fatal("slash did not focus search")
		}
		m.filter.SetValue("web")
		m.apply()
		m.search(false)
		m.marked = []string{"web"}
		esc := tea.KeyPressMsg{Code: tea.KeyEsc}
		m.listCommand(esc)
		if m.filter.Value() != "" || (m.selected() != nil) != selected || !m.isMarked("web") || m.picking == nil {
			t.Fatal("filter did not take precedence over marks and pick")
		}
		m.listCommand(esc)
		if m.marked != nil || m.picking == nil || m.active != 0 {
			t.Fatal("marks did not take precedence over pick")
		}
		checkStatus(t, m, "choose a host for the new pane", false)
		m.listCommand(esc)
		if m.picking != nil || m.tab() != tb || m.status != "" {
			t.Fatal("pick did not return to its tab and clear the hint")
		}
		m.switchTab(0)
		m.listCommand(esc)
		if m.tab() != tb {
			t.Fatal("plain escape did not return to the last tab")
		}
	})
}

func TestListQuitAndConnect(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		t.Cleanup(m.shutdown)
		for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}} {
			checkQuit(t, m.listCommand(key))
		}
		cmd := m.listCommand(tea.KeyPressMsg{Code: tea.KeyEnter})
		if !selected {
			if cmd != nil || m.conn != nil || m.ov != nil || m.status != "" {
				t.Fatal("empty enter started a login or changed status")
			}
			return
		}
		if cmd == nil || m.conn == nil || m.ov != m.conn || m.conn.label != "web" || !m.conn.s.Retry().SavedOnly {
			t.Fatalf("enter: login %v, status %q", m.conn, m.status)
		}
	})
}

func TestListLocalShell(t *testing.T) {
	withListSelection(t, func(t *testing.T, m *model, selected bool) {
		t.Setenv("SHELL", "/bin/cat")
		var target *tab
		if selected {
			p := mkSession(t, "db", m.tenant)
			target = &tab{tenant: m.tenant, root: &node{p: p}, focus: p}
			p.t = target
			m.insertTab(target)
			m.pick(target, true)
		}
		cmd := m.listCommand(digitKey("!"))
		if m.conn == nil || m.conn.s == nil {
			t.Fatalf("local login failed: %q", m.status)
		}
		s := m.conn.s
		t.Cleanup(func() { s.Close(); s.Finish() })
		if cmd == nil || m.ov != m.conn || !s.Retry().Local || m.picking != nil || m.status != "" {
			t.Fatalf("local login: overlay %T, pick %v, status %q", m.ov, m.picking, m.status)
		}
		if m.batch == nil || m.batch.t != target || m.batch.wide != selected {
			t.Fatalf("unexpected local shell destination: %+v", m.batch)
		}
	})
}
