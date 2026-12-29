package tui

import (
	"slices"
	"testing"
)

func checkGuestLabels(t *testing.T, u *menu, want ...string) {
	t.Helper()
	var labels []string
	for _, it := range u.items {
		labels = append(labels, it.label)
	}
	if !slices.Equal(labels, want) {
		t.Fatalf("guest menu %q, want %q", labels, want)
	}
}

func TestGuestMenuTree(t *testing.T) {
	m, mk := guestModel(t)
	here := mk("web", "app1")
	db := mk("db", "app2")
	p := mkSession(t, "cache", "app2")
	first := db.focus
	db.split(first, p, true)
	db.focus = p
	log := mk("log", "app2")
	log.name = "errors"
	m.switchTab(m.tabIndex(here))
	m.pinGuest(p)
	m.addGuest(here, log.focus)
	here.focus = p

	u := m.guestMenu(here, false)
	checkGuestLabels(t, u,
		"app2", "├ 1 db", "│ ├ db", "│ └ cache ✓  ⚑", "└ 2 errors · log ✓",
		"+ a local shell in a new tab")
	if u.ttl != "show a pane here" {
		t.Fatalf("guest menu title %q", u.ttl)
	}
	if u.cur != 3 || u.next(-1, 1) != 2 {
		t.Fatalf("cursor %d, first selectable %d", u.cur, u.next(-1, 1))
	}
	u.items[u.cur].run(m)
	checkPinnedNotice(t, m, "cache")
	u.items[2].run(m)
	if here.focus != first || !slices.Equal(here.guests(), []*pane{p, log.focus, first}) {
		t.Fatal("selecting the first child did not add and focus that pane")
	}
}

func TestGuestMenuHomePins(t *testing.T) {
	m, mk := guestModel(t)
	here := mk("web", "app1")
	first := here.focus
	second := mkSession(t, "db", "app1")
	here.split(first, second, true)
	m.switchTab(m.tabIndex(here))
	m.pinGuest(second)
	m.pinGuest(first)
	here.zoom = true
	m.relayout(here)

	u := m.guestMenu(here, false)
	checkGuestLabels(t, u, "pinned in every tab", "├ db  ⚑", "└ web  ⚑", "+ a local shell in a new tab")
	if u.cur != 1 {
		t.Fatalf("home pin cursor %d, want 1", u.cur)
	}
	u.items[u.cur].run(m)
	if w, h := size(second); here.focus != second || !here.zoom || w != m.w || h != m.h-1 {
		t.Fatalf("zoomed home pin: focus %p, size %dx%d", here.focus, w, h)
	}
	checkPinnedNotice(t, m, "db")

	here.focus = first
	m.relayout(here)
	u = m.guestMenu(here, true)
	u.items[menuItemIndex(t, u, "db")].run(m)
	if !slices.Equal(m.pinned, []*pane{first}) || here.focus != first {
		t.Fatal("unpinning at home changed focus or the wrong pin")
	}
}

func checkPinnedNotice(t *testing.T, m *model, name string) {
	t.Helper()
	if m.status != name+" is pinned · "+m.prefixHint()+" G unpins" || !m.brief || !m.isErr {
		t.Fatalf("pinned notice %q, brief=%t, error=%t", m.status, m.brief, m.isErr)
	}
}

func TestGuestMenuDeferredChoice(t *testing.T) {
	m, mk := guestModel(t)
	here, other := mk("web", "app1"), mk("db", "app2")
	m.switchTab(m.tabIndex(here))
	p := other.focus
	u := m.guestMenu(here, true)
	choose := u.items[menuItemIndex(t, u, "db")].run
	choose(m)
	if !m.isPinned(p) || here.focus != p {
		t.Fatal("pin did not show and focus the selected pane")
	}
	choose(m)
	if m.isPinned(p) || here.root.find(p) != nil {
		t.Fatal("the saved action did not use the current pin state")
	}
	p.done = true
	m.closePane(p)
	if choose(m) != nil || m.isPinned(p) || here.root.find(p) != nil {
		t.Fatal("the saved action pinned a closed pane")
	}
}

func TestGuestMenuAfterTabSwitch(t *testing.T) {
	m, mk := guestModel(t)
	here, other := mk("web", "app1"), mk("db", "app2")
	m.switchTab(m.tabIndex(here))
	p := here.focus
	m.pinGuest(p)
	show, pin := m.guestMenu(here, false), m.guestMenu(here, true)
	m.switchTab(m.tabIndex(other))
	t.Setenv("SHELL", "/bin/true")
	gen := m.statusGen
	for _, u := range []*menu{show, pin} {
		for _, it := range u.items {
			if it.run != nil && (it.run(m) != nil || m.statusGen != gen) {
				t.Fatalf("stale %q ran after switching tabs", it.label)
			}
		}
	}
	if !slices.Equal(m.pinned, []*pane{p}) || len(here.guests()) != 0 || m.batch != nil {
		t.Fatal("a stale menu changed pins, guests or the login batch")
	}
}

func TestGuestMenuLocalShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/cat")
	for _, pin := range []bool{false, true} {
		m, mk := guestModel(t)
		here := mk("web", "app1")
		m.switchTab(m.tabIndex(here))
		u := m.guestMenu(here, pin)
		cmd := u.items[u.cur].run(m)
		c := m.conn
		if c == nil {
			t.Fatalf("pin=%t: no login: %s", pin, m.status)
		}
		m.endConn(c)
		c.s.Close()
		c.s.Finish()
		if r := c.s.Retry(); cmd == nil || !r.Local || r.Tenant != "app1" {
			t.Fatalf("pin=%t: expected a local shell in app1", pin)
		}
		if b := m.batch; b == nil || b.t != nil || b.guestOf != here || b.pin != pin {
			t.Fatalf("pin=%t: unexpected guest batch %+v", pin, b)
		}
	}
}
