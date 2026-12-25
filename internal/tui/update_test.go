package tui

import (
	"errors"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/creack/pty"
)

func TestExpiryBypassesUpdateWork(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		gen                   int
		isErr, brief, picking bool
		want                  string
	}{
		{"old", 2, false, false, false, "message"},
		{"error", 3, true, false, false, "message"},
		{"slip", 3, true, true, false, ""},
		{"picking", 3, false, false, true, "message"},
		{"slip while picking", 3, true, true, true, "message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stale := &menu{valid: func() bool { return false }}
			m := &model{status: "message", statusGen: 3, isErr: tc.isErr, brief: tc.brief,
				ov: stale, hold: &hold{}, down: &point{}, pasting: &inputPaste{}}
			if tc.picking {
				m.picking = &batch{}
			}
			_, cmd := m.Update(statusExpireMsg{tc.gen})
			checkStatus(t, m, tc.want, tc.isErr)
			if cmd != nil || m.noteDone != tc.gen || m.statusTimed != 0 || m.holdTick || m.ov != stale || m.down == nil {
				t.Fatalf("expiry ran normal update work or recorded the wrong generation: %d", m.noteDone)
			}
			if m.pasting != nil {
				t.Fatal("expiry skipped deferred paste cancellation")
			}
			m.Update(statusExpireMsg{1})
			if m.noteDone != tc.gen {
				t.Fatal("late expiry moved the tab note generation backwards")
			}
		})
	}
}

func TestHoldAndStatusTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		m.active = 0
		start := time.Now()
		m.hold = &hold{at: start, started: start, panes: []*pane{left}}
		_, cmd := m.Update(copiedMsg{n: 4, label: "web"})
		checkStatus(t, m, "copied 4 characters from web", false)
		if cmd == nil || !m.holdTick || m.statusTimed != 1 {
			t.Fatal("missing hold or status timer")
		}
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) != 2 {
			t.Fatalf("expected two timers, got %d", len(batch))
		}
		if _, extra := m.Update(tea.FocusMsg{}); extra != nil {
			t.Fatal("duplicate timer")
		}
		if tick := batch[0](); tick != (holdTickMsg{}) || time.Since(start) != holdStep {
			t.Fatalf("first timer: %T after %v", tick, time.Since(start))
		}
		_, next := m.Update(holdTickMsg{})
		if next == nil || !m.holdTick || m.hold == nil {
			t.Fatal("unfinished hold did not reschedule")
		}
		m.hold.started = start.Add(-holdMax)
		if extra := run(m, next); extra != nil || m.holdTick || m.hold != nil {
			t.Fatal("finished hold kept ticking")
		}
		expiry := batch[1]()
		if expiry != (statusExpireMsg{1}) || time.Since(start) != statusTTL {
			t.Fatalf("second timer: %v after %v", expiry, time.Since(start))
		}
		if _, extra := m.Update(expiry); extra != nil || m.status != "" || m.noteDone != 1 {
			t.Fatal("status did not expire exactly once")
		}
	})
}

func TestOfferAfterStaleMenuAndLogin(t *testing.T) {
	first, second := &confirm{ttl: "first"}, &confirm{ttl: "second"}
	valid := true
	u := &menu{valid: func() bool { return valid }}
	m := &model{ov: u, offers: []*confirm{first, second}, hold: &hold{}, down: &point{}}
	m.Update(tea.FocusMsg{})
	if m.ov != u || len(m.offers) != 2 || m.hold == nil || m.down == nil {
		t.Fatal("offer displaced a valid menu")
	}
	m.conn = &connecting{}
	m.Update(applyMsg(func(*model) tea.Cmd { valid = false; return nil }))
	if m.ov != nil || len(m.offers) != 2 || m.hold != nil || m.down != nil {
		t.Fatal("stale menu or its mouse state survived, or an offer interrupted login")
	}
	m.conn = nil
	m.setStatus("previous", false)
	m.Update(copiedMsg{err: errors.New("denied"), n: 4, label: "web"})
	checkStatus(t, m, "copy failed: denied", true)
	if m.ov != first || len(m.offers) != 1 || m.offers[0] != second || m.ovGen != 1 || m.statusGen != 2 {
		t.Fatalf("first offer: overlay %T, remaining %d, generations %d/%d", m.ov, len(m.offers), m.ovGen, m.statusGen)
	}
	m.Update(digitKey("n"))
	if m.ov != second || len(m.offers) != 0 || m.ovGen != 1 {
		t.Fatal("replacing the first offer reset the overlay generation")
	}
}

func TestStaleMenuReleasesOfferImmediately(t *testing.T) {
	offer := &confirm{}
	m := &model{ov: &menu{valid: func() bool { return false }}, hold: &hold{}, down: &point{},
		offers: []*confirm{offer}, ovGen: 2, statusGen: 3}
	_, cmd := m.Update(tea.BlurMsg{})
	if cmd != nil || m.holdTick || m.hold != nil || m.down != nil || m.ov != offer || m.ovGen != 2 || len(m.offers) != 0 {
		t.Fatal("stale menu did not yield to the offer before scheduling a hold tick")
	}
}

func TestWindowSizeDuringLogin(t *testing.T) {
	m, mk := guestModel(t)
	front, back := mk("web", m.tenant), mk("db", "app2")
	m.switchTab(m.tabIndex(front))
	t.Setenv("SHELL", "/bin/cat")
	m.openLocal()
	if m.conn == nil || m.conn.s == nil {
		t.Fatalf("starting local session: %q", m.status)
	}
	s := m.conn.s
	t.Cleanup(func() { s.Close(); s.Finish() })
	pt := s.Attach(io.Discard).(*os.File)
	for _, width := range []int{84, 17} {
		m.hold, m.down, m.clickAt = &hold{}, &point{}, time.Now()
		m.prefix, m.pending = true, "d"
		sized(m, width, 12)
		if !m.sized || m.w != width || m.h != 12 || m.hold != nil || m.down != nil || !m.clickAt.IsZero() {
			t.Fatalf("resize to %d left stale geometry or mouse state", width)
		}
		if width == 84 && (!m.prefix || m.pending != "d") || width == 17 && (m.prefix || m.pending != "") {
			t.Fatalf("width %d: prefix %v, pending %q", width, m.prefix, m.pending)
		}
		if rows, cols, err := pty.Getsize(pt); err != nil || rows != 11 || cols != width {
			t.Fatalf("login pty: %dx%d, error %v", cols, rows, err)
		}
		for _, tb := range []*tab{front, back} {
			if w, h := size(tb.focus); w != width || h != 11 {
				t.Fatalf("tab %s: %dx%d", tb.name, w, h)
			}
		}
	}
}

func TestOldTicksDuringNewLoginAndDrag(t *testing.T) {
	m, left, _ := mousePanes(t)
	old, current := &connecting{}, &connecting{}
	m.conn = current
	m.drag, m.ticking, m.tickGen = left, true, 4
	m.dragAt = point{1, 2}
	if _, cmd := m.update(connTickMsg{old}); cmd != nil || current.frame != 0 || old.frame != 0 {
		t.Fatal("stale login tick advanced a spinner")
	}
	if _, cmd := m.update(dragTickMsg{3}); cmd != nil || !m.ticking || m.drag != left || m.tickGen != 4 {
		t.Fatal("stale drag tick changed current drag")
	}
	m.update(dragTickMsg{4})
	if m.ticking {
		t.Fatal("current tick did not stop scrolling inside the pane")
	}
}

func TestFocusAcrossOffer(t *testing.T) {
	m, left, _ := mousePanes(t)
	m.Update(tea.FocusMsg{})
	if m.blurred || m.focused != left {
		t.Fatal("pane did not gain focus")
	}
	m.Update(tea.BlurMsg{})
	if !m.blurred || m.focused != nil {
		t.Fatal("blur kept pane focus")
	}
	m.offers = []*confirm{{}}
	m.Update(tea.FocusMsg{})
	if m.blurred || m.focused != nil || m.ov == nil {
		t.Fatal("focus reached the pane before the pending offer")
	}
	m.Update(digitKey("n"))
	if m.focused != left {
		t.Fatal("closing offer did not restore pane focus")
	}
}
