package tui

import (
	"slices"
	"testing"
)

func TestGuestPinExisting(t *testing.T) {
	m, mk := guestModel(t)
	home, web, db := mk("agent", "global"), mk("web", "app1"), mk("db", "app2")
	p, focus := home.focus, web.focus
	m.switchTab(m.tabIndex(web))
	for _, tab := range []*tab{web, db} {
		m.insertGuest(tab, p)
		tab.zoom = true
		m.relayout(tab)
	}

	m.pinGuest(p)
	if web.focus != focus || m.guest != p || len(p.shown) != 1 {
		t.Fatal("pinning an existing guest must announce it without taking focus")
	}
	checkPinnedSize(t, p, 40)
	for _, tab := range []*tab{web, db} {
		if tab.zoom || !slices.Equal(tab.guests(), []*pane{p}) {
			t.Fatalf("%s must show the guest exactly once without zoom", tab.name)
		}
		checkPinnedSize(t, tab.focus, 59)
	}
}

func TestGuestPinFromHostList(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	p, focus := home.focus, web.focus
	m.switchTab(0)

	m.pinGuest(p)
	if web.focus != focus || m.guest != nil || len(p.shown) != 0 {
		t.Fatal("pinning off screen changed focus or announced the guest")
	}
	checkPinnedSize(t, p, 40)

	m.switchTab(m.tabIndex(web))
	web.zoom = true
	select {
	case <-p.shown:
	default:
	}
	m.pinGuest(p)
	if web.focus != focus || m.guest != nil || len(p.shown) != 0 {
		t.Fatal("pinning twice changed focus or announced the guest")
	}
	if !web.zoom || !slices.Equal(m.pinned, []*pane{p}) {
		t.Fatal("pinning twice changed zoom or duplicated the pin")
	}
}

func checkPinnedSize(t *testing.T, p *pane, width int) {
	t.Helper()
	if w, h := size(p); w != width || h != 20 {
		t.Fatalf("%s size %dx%d, want %dx20", p.t.name, w, h, width)
	}
}
