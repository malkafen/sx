package tui

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/resurrect"
)

func TestRestoreOrphanTabNumbers(t *testing.T) {
	for _, renumber := range []bool{false, true} {
		t.Run(fmt.Sprintf("renumber=%v", renumber), func(t *testing.T) {
			setup(t, "lab", "other")
			tab := func(tenant, name string, num int) resurrect.Tab {
				p := &resurrect.Pane{Tenant: tenant, Target: name}
				return resurrect.Tab{Name: name, Num: num, Root: &resurrect.Node{Pane: p}}
			}
			snap := &resurrect.Snapshot{Active: 7, ActiveTenant: "lab", Tabs: []resurrect.Tab{
				tab("gone", "first", 7), tab("lab", "active", 7),
				tab("other", "away", 7), tab("lost", "second", 2), tab("lab", "local", 4),
			}}
			m := &model{tenant: "lab", w: 80, h: 24, renumber: renumber}
			queue := m.applySnapshot(snap)
			for _, p := range m.allPanes() {
				t.Cleanup(p.scr.close)
			}
			var got []string
			for _, p := range queue {
				got = append(got, fmt.Sprintf("%s:%s:%d", p.s.Tenant(), p.s.Retry().Target, p.t.num))
			}
			want := []string{"lab:active:7", "lab:first:1", "lab:second:2", "lab:local:4", "other:away:7"}
			if renumber {
				want = []string{"lab:active:4", "lab:first:1", "lab:second:2", "lab:local:3", "other:away:1"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("reconnect order %v, want %v", got, want)
			}
			if m.tab() != queue[0].t || m.lastSeenTab() != m.active {
				t.Fatalf("active tab %d, last seen %d", m.active, m.lastSeenTab())
			}
		})
	}
}

func TestRestoreStartWaitsForWindow(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab", Target: "web"}).(*model)
	t.Cleanup(m.shutdown)
	m.ov = &text{ttl: "keys"}
	if cmd := m.begin(); cmd != nil || !m.openWait || m.start.Target != "web" {
		t.Fatal("start target did not wait for the window")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.openWait || m.start.Target != "" || m.filter.Value() != "web" || m.ov != nil {
		t.Fatalf("after closing: waiting %v, target %q, filter %q, overlay %T", m.openWait, m.start.Target, m.filter.Value(), m.ov)
	}
}

func TestSavePeriodicGeneration(t *testing.T) {
	setup(t, "lab")
	m := &model{restore: newStore(t), saver: &saver{}, every: time.Minute, saveGen: 2, everyGen: 3}
	synctest.Test(t, func(t *testing.T) {
		if cmd, ok := m.saveUpdate(saveTickMsg{gen: 2}); !ok || cmd != nil || m.saveSeq != 0 {
			t.Fatal("stale periodic tick triggered a save")
		}
		start := time.Now()
		cmd, ok := m.saveUpdate(saveTickMsg{gen: 3})
		if !ok || cmd == nil || m.saveSeq != 1 || m.saveGen != 2 || m.everyGen != 4 {
			t.Fatal("current tick did not schedule one independent save")
		}
		batch := cmd().(tea.BatchMsg)
		if len(batch) != 2 {
			t.Fatalf("got %d commands", len(batch))
		}
		checkPeriodicSave(t, batch, start)
	})
}

func checkPeriodicSave(t *testing.T, batch tea.BatchMsg, start time.Time) {
	t.Helper()
	if msg, ok := batch[0]().(layoutSavedMsg); !ok || msg.err != nil || msg.manual || !msg.changed {
		t.Fatalf("periodic save: %+v", msg)
	}
	if tick := batch[1](); tick != (saveTickMsg{gen: 4}) || time.Since(start) != time.Minute {
		t.Fatalf("next tick %+v after %v", tick, time.Since(start))
	}
}

func TestSaveErrorReporting(t *testing.T) {
	m := &model{}
	full := errors.New("full")
	denied := errors.New("denied")
	for _, tc := range []struct {
		msg          layoutSavedMsg
		gen          int
		last, status string
	}{
		{layoutSavedMsg{err: full}, 1, "full", "layout not saved: full"},
		{layoutSavedMsg{err: full, manual: true}, 2, "full", "layout not saved: full"},
		{layoutSavedMsg{err: denied}, 3, "denied", "layout not saved: denied"},
		{layoutSavedMsg{changed: true}, 3, "", "layout not saved: denied"},
		{layoutSavedMsg{err: denied}, 4, "denied", "layout not saved: denied"},
	} {
		if cmd, ok := m.saveUpdate(tc.msg); cmd != nil || !ok || m.saveErr != tc.last || m.statusGen != tc.gen {
			t.Fatalf("%+v: last error %q, generation %d", tc.msg, m.saveErr, m.statusGen)
		}
		checkStatus(t, m, tc.status, true)
	}
}
