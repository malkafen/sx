package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestHoldDone: a hold ends once every resized pane has redrawn and gone
// quiet, after holdIdle for a pane that writes nothing, and after holdMax
// for one that keeps writing.
func TestHoldDone(t *testing.T) {
	p := mkPane("agent", true, 0)
	defer p.scr.close()
	at := time.Now()
	h := &hold{started: at, at: at, panes: []*pane{p}}
	set := func(d time.Duration) {
		p.scr.mu.Lock()
		p.scr.outAt = at.Add(d)
		p.scr.mu.Unlock()
	}
	steps := []struct {
		out, now time.Duration
		done     bool
	}{
		{-time.Second, 10 * time.Millisecond, false},
		{-time.Second, holdIdle, true},
		{5 * time.Millisecond, 10 * time.Millisecond, false},
		{5 * time.Millisecond, 5*time.Millisecond + holdQuiet, true},
		{149 * time.Millisecond, 150 * time.Millisecond, false},
		{199 * time.Millisecond, holdMax, true},
	}
	for _, s := range steps {
		set(s.out)
		if got := h.done(at.Add(s.now)); got != s.done {
			t.Fatalf("output at %v, now %v: done %v, want %v", s.out, s.now, got, s.done)
		}
	}
}

// TestHoldOnSwitch: showing a tab that resizes a guest keeps the last frame
// until the guest has redrawn; a quick second switch keeps that frame.
func TestHoldOnSwitch(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	m.hold = nil
	before := m.View().Content

	m.switchTab(m.tabIndex(home))
	if m.hold == nil || m.View().Content != before {
		t.Fatal("showing the home tab did not hold the frame")
	}
	m.switchTab(m.tabIndex(web))
	if m.View().Content != before {
		t.Fatal("a second switch changed the held frame")
	}
	m.hold.started = time.Now().Add(-holdMax)
	m.Update(holdTickMsg{})
	if m.hold != nil {
		t.Fatal("the hold did not end")
	}

	m.resizePanes(home)
	m.switchTab(m.tabIndex(home))
	m.hold = nil
	other := mk("other", "global")
	m.switchTab(m.tabIndex(other))
	if m.hold != nil {
		t.Fatal("a switch that resizes nothing held the frame")
	}
}

// TestHoldWindowResize: a window resize ends a hold: the frame kept has the
// old geometry.
func TestHoldWindowResize(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, home.root.p)
	m.hold = nil
	before := m.View().Content
	m.switchTab(m.tabIndex(home))
	if m.hold == nil {
		t.Fatal("showing the home tab did not hold the frame")
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	if m.hold != nil {
		t.Fatal("a window resize kept the hold")
	}
	if m.View().Content == before {
		t.Fatal("View still returns the frame of the old geometry")
	}
}

func TestManualResizeEndsHold(t *testing.T) {
	for _, mode := range []string{"key", "drag"} {
		t.Run(mode, func(t *testing.T) {
			m, mk := guestModel(t)
			home, web := mk("agent", "global"), mk("web", "app1")
			m.switchTab(m.tabIndex(web))
			before := m.View().Content
			m.addGuest(web, home.root.p)
			if m.hold == nil || m.View().Content != before {
				t.Fatal("adding a guest did not hold the previous frame")
			}

			if mode == "key" {
				m.prefixCmd(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl})
			} else {
				n := web.root
				m.dragBorder(&borderDrag{web, n, n.a, n.b}, 50, 0)
			}
			if m.View().Content == before {
				t.Fatal("manual resize left the old frame on screen")
			}
		})
	}
}

func TestHoldMaxAcrossRepeatedSwitches(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "app1"), mk("web", "app1")
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, home.root.p)
	m.hold = nil
	m.View()
	m.switchTab(m.tabIndex(home))
	if m.hold == nil {
		t.Fatal("switch did not hold the previous frame")
	}
	started := time.Now()
	for {
		time.Sleep(10 * time.Millisecond)
		if m.tab() == home {
			m.switchTab(m.tabIndex(web))
		} else {
			m.switchTab(m.tabIndex(home))
		}
		m.Update(holdTickMsg{})
		if m.hold == nil {
			return
		}
		if time.Since(started) >= holdMax+100*time.Millisecond {
			t.Fatal("repeated switches kept the old frame beyond the maximum hold")
		}
	}
}

func TestSwitchWithoutResizeEndsHold(t *testing.T) {
	for _, destination := range []string{"tab", "roamed", "list", "close"} {
		t.Run(destination, func(t *testing.T) {
			m, mk := guestModel(t)
			home, web, other := mk("agent", "app1"), mk("web", "app1"), mk("other", "app1")
			m.switchTab(m.tabIndex(web))
			if destination == "roamed" {
				m.addGuest(web, other.root.p)
				m.hideGuest(web, other.root.p)
				m.resizePanes(other)
			}
			m.addGuest(web, home.root.p)
			m.hold = nil
			before := m.View().Content
			m.switchTab(m.tabIndex(home))
			if m.hold == nil {
				t.Fatal("switch to the guest's home did not hold a frame")
			}
			switch destination {
			case "tab", "roamed":
				m.switchTab(m.tabIndex(other))
			case "list":
				m.switchTab(0)
			case "close":
				m.closePane(home.root.p)
			}
			if m.View().Content == before {
				t.Fatal("switch without a resize left the old tab visible")
			}
		})
	}
}
