package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

func TestStatsStaleTick(t *testing.T) {
	p := &pane{s: &app.Session{}}
	m := &model{tabs: []*tab{{focus: p}}, active: 1, statsGen: 2}
	if cmd, ok := m.statsUpdate(statsTickMsg{1}); !ok || cmd != nil || p.st != (paneStats{}) || m.statsGen != 2 {
		t.Fatal("stale tick changed state or rescheduled")
	}
	if cmd, ok := m.statsUpdate(nil); ok || cmd != nil {
		t.Fatal("handled an unrelated message")
	}
}

func TestStatsTickSchedule(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		stats, away, busy, known bool
		tries, wantTries         int
		sample                   bool
	}{
		{name: "first try", wantTries: 1, sample: true},
		{name: "last try", tries: 11, wantTries: 12, sample: true},
		{name: "limit", tries: 12, wantTries: 12},
		{name: "already busy", busy: true, wantTries: 1},
		{name: "uptime known", known: true},
		{name: "load on without uptime", stats: true, sample: true},
		{name: "away", away: true},
		{name: "away with load", away: true, stats: true},
		{name: "load on", stats: true, known: true, tries: 12, wantTries: 12, sample: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &pane{s: &app.Session{}, st: paneStats{tries: tc.tries, busy: tc.busy}}
				if tc.known {
					p.st.upAt = time.Now()
				}
				want := p.st
				want.tries = tc.wantTries
				want.busy, want.tried = tc.busy || tc.sample, tc.sample
				m := &model{tabs: []*tab{{}, {focus: p}}, active: 2, away: tc.away, stats: tc.stats, statsGen: 2}
				start := time.Now()
				cmd, ok := m.statsUpdate(statsTickMsg{2})
				if !ok || cmd == nil || p.st != want || m.statsGen != 2 {
					t.Fatalf("tick: handled %t, scheduled %t, state %+v, want %+v", ok, cmd != nil, p.st, want)
				}
				m.statsGen++
				m.active = 1
				time.Sleep(time.Second)
				msg := statsTimerResult(t, cmd, p, tc.sample)
				if p.st != want {
					t.Fatalf("tick commands changed pane stats: %+v", p.st)
				}
				if msg != (statsTickMsg{2}) || time.Since(start) != 5*time.Second {
					t.Fatalf("next tick %#v after %s", msg, time.Since(start))
				}
			})
		})
	}
}

func statsTimerResult(t *testing.T, cmd tea.Cmd, p *pane, sample bool) tea.Msg {
	t.Helper()
	msg := cmd()
	if !sample {
		return msg
	}
	batch, ok := msg.(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("expected a sample and a timer, got %#v", msg)
	}
	checkStatsSample(t, batch[0], p)
	return batch[1]()
}

func TestStatsUptimeSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct{ stats, away, sample bool }{
			{false, false, true},
			{true, false, false},
			{false, true, false},
			{true, true, false},
		} {
			p := &pane{s: &app.Session{}, st: paneStats{upAt: time.Now(), tries: 12}}
			want := p.st
			want.busy, want.tried = tc.sample, tc.sample
			m := &model{tabs: []*tab{{}, {focus: p}}, active: 2, stats: tc.stats, away: tc.away, uptime: "2h"}
			start := time.Now()
			cmd, ok := m.statsUpdate(uptimeMsg{"3h"})
			if !ok || cmd == nil || m.uptime != "3h" || p.st != want {
				t.Fatalf("stats %t, away %t: uptime %q, state %+v, want %+v", tc.stats, tc.away, m.uptime, p.st, want)
			}
			m.active = 1
			time.Sleep(time.Second)
			msg := statsTimerResult(t, cmd, p, tc.sample)
			if p.st != want {
				t.Fatalf("uptime commands changed pane stats: %+v", p.st)
			}
			if _, ok := msg.(uptimeMsg); !ok || time.Since(start) != 5*time.Minute {
				t.Fatalf("next uptime %T after %s", msg, time.Since(start))
			}
		}
	})
}

func TestStatsWithoutFocus(t *testing.T) {
	for _, active := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			m := &model{tabs: []*tab{{}}, active: active, away: true, stats: true}
			if cmd, ok := m.statsUpdate(awayMsg(false)); !ok || cmd != nil || m.away {
				t.Fatal("attach without focus scheduled a sample")
			}
			if cmd, ok := m.statsUpdate(statsTickMsg{}); !ok || cmd == nil || cmd() != (statsTickMsg{}) {
				t.Fatal("tick without focus did not reschedule")
			}
			m.stats = false
			cmd, ok := m.statsUpdate(uptimeMsg{})
			if !ok || cmd == nil {
				t.Fatal("uptime without focus did not reschedule")
			}
			if _, ok := cmd().(uptimeMsg); !ok {
				t.Fatal("expected uptime timer only")
			}
		})
	}
}

func TestStatsAttachment(t *testing.T) {
	p := &pane{s: &app.Session{}}
	m := &model{tabs: []*tab{{}, {focus: p}}, active: 2}
	for _, tc := range []struct{ stats, away, sample bool }{
		{false, true, false},
		{false, false, false},
		{true, true, false},
		{true, false, true},
	} {
		m.stats = tc.stats
		want := paneStats{busy: tc.sample, tried: tc.sample}
		cmd, ok := m.statsUpdate(awayMsg(tc.away))
		if !ok || m.away != tc.away || p.st != want || (cmd != nil) != tc.sample {
			t.Fatalf("stats %t, away %t: handled %t, command %t, state %+v", tc.stats, tc.away, ok, cmd != nil, p.st)
		}
		if cmd != nil {
			m.active = 1
			checkStatsSample(t, cmd, p)
		}
	}
}
