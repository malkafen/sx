package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/sysstat"
)

func TestStatsSampleError(t *testing.T) {
	p := &pane{st: paneStats{
		prev: sysstat.Sample{CPUTotal: 8}, use: sysstat.Usage{CPU: 20},
		busy: true, ok: true, tried: true, up: time.Hour, upAt: time.Now(), tries: 3,
	}}
	m := &model{stats: true}
	want := p.st
	want.ok, want.busy = false, false
	msg := statsMsg{p: p, smp: sysstat.Sample{Uptime: time.Minute}, err: app.ErrNoSample}
	if cmd, ok := m.statsUpdate(msg); !ok || cmd != nil || p.st != want {
		t.Fatalf("failed sample: handled %t, command %t, state %+v", ok, cmd != nil, p.st)
	}
}

func TestStatsCounterRollback(t *testing.T) {
	for _, known := range []bool{true, false} {
		at := time.Now()
		p := &pane{st: paneStats{
			prev: sysstat.Sample{CPUTotal: 50}, use: sysstat.Usage{CPU: 30},
			ok: known, busy: true, up: time.Hour, upAt: at,
		}}
		m := &model{stats: true}
		smp := sysstat.Sample{CPUTotal: 12, MemTotal: 4, MemAvail: 1}
		want := paneStats{
			prev: smp, use: sysstat.Usage{CPU: -1, Mem: 75, Disk: -1},
			ok: true, up: time.Hour, upAt: at,
		}
		if known {
			want.use.CPU = 30
		}
		if cmd, ok := m.statsUpdate(statsMsg{p: p, smp: smp}); !ok || cmd != nil || p.st != want {
			t.Fatalf("previous CPU known %t: handled %t, command %t, state %+v, want %+v", known, ok, cmd != nil, p.st, want)
		}
	}
}

func TestStatsIdleCPU(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{stats: true}
		p := &pane{st: paneStats{
			prev: sysstat.Sample{CPUTotal: 10, CPUBusy: 3}, use: sysstat.Usage{CPU: 30},
			ok: true, busy: true, up: time.Hour, upAt: time.Now(),
		}}
		time.Sleep(time.Second)
		smp := sysstat.Sample{CPUTotal: 20, CPUBusy: 3, Uptime: time.Hour + time.Second}
		want := paneStats{
			prev: smp, use: sysstat.Usage{CPU: 0, Mem: -1, Disk: -1},
			ok: true, up: smp.Uptime, upAt: time.Now(),
		}
		if cmd, ok := m.statsUpdate(statsMsg{p: p, smp: smp}); !ok || cmd != nil || p.st != want {
			t.Fatalf("idle CPU: handled %t, command %t, state %+v, want %+v", ok, cmd != nil, p.st, want)
		}
	})
}

func TestStatsFollowUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &pane{s: &app.Session{}, st: paneStats{busy: true, tried: true}}
		first := &pane{s: &app.Session{}}
		tb := &tab{focus: first}
		m := &model{stats: true, tabs: []*tab{tb}, active: 1}
		start := time.Now()
		smp := sysstat.Sample{CPUTotal: 8, CPUBusy: 3, Uptime: 2 * time.Hour}
		want := paneStats{
			prev: smp, use: smp.Usage(sysstat.Sample{}), ok: true, tried: true,
			up: smp.Uptime, upAt: start,
		}
		next, ok := m.statsUpdate(statsMsg{p: p, smp: smp})
		if !ok || next == nil || p.st != want {
			t.Fatalf("first sample: handled %t, follow-up %t, state %+v", ok, next != nil, p.st)
		}
		before := paneStats{
			prev: sysstat.Sample{CPUTotal: 50}, use: sysstat.Usage{CPU: 30},
			ok: true, tried: true, up: time.Hour, upAt: start, tries: 2,
		}
		other := &pane{s: &app.Session{}, st: before}
		tb.focus = other
		msg := next()
		if msg != (statsNowMsg{p}) || time.Since(start) != time.Second {
			t.Fatalf("follow-up %#v after %s", msg, time.Since(start))
		}
		cmd, ok := m.statsUpdate(msg)
		want.busy = true
		if !ok || cmd == nil || p.st != want {
			t.Fatalf("follow-up: handled %t, command %t, state %+v, want %+v", ok, cmd != nil, p.st, want)
		}
		checkStatsSample(t, cmd, p)
		checkUnrelatedStats(t, first, paneStats{})
		checkUnrelatedStats(t, other, before)
	})
}

func checkUnrelatedStats(t *testing.T, p *pane, want paneStats) {
	t.Helper()
	if p.st != want {
		t.Fatalf("follow-up changed an unrelated pane: %+v, want %+v", p.st, want)
	}
}

func TestStatsFirstCPU(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{stats: true}
		p := &pane{}
		for _, tc := range []struct {
			total    uint64
			followUp bool
		}{{0, false}, {3, true}, {5, false}} {
			msg := statsMsg{p: p, smp: sysstat.Sample{CPUTotal: tc.total}}
			cmd, ok := m.statsUpdate(msg)
			if !ok || (cmd != nil) != tc.followUp || p.st.prev != msg.smp || !p.st.ok {
				t.Fatalf("CPU total %d: handled %t, follow-up %t, state %+v", tc.total, ok, cmd != nil, p.st)
			}
		}
	})
}

func checkStatsSample(t *testing.T, cmd tea.Cmd, p *pane) {
	t.Helper()
	before := p.st
	if got, ok := cmd().(statsMsg); !ok || got.p != p || got.err != app.ErrNoSample {
		t.Fatalf("unexpected sample %#v", got)
	}
	if p.st != before {
		t.Fatalf("sample command changed pane stats from %+v to %+v", before, p.st)
	}
}

func TestStatsDisabled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &pane{s: &app.Session{}, st: paneStats{busy: true}}
		m := &model{}
		smp := sysstat.Sample{CPUTotal: 8, Uptime: time.Hour}
		want := paneStats{prev: smp, use: smp.Usage(sysstat.Sample{}), ok: true, up: time.Hour, upAt: time.Now()}
		if cmd, ok := m.statsUpdate(statsMsg{p: p, smp: smp}); !ok || cmd != nil || p.st != want {
			t.Fatalf("load off: handled %t, command %t, state %+v, want %+v", ok, cmd != nil, p.st, want)
		}
		if cmd, ok := m.statsUpdate(statsNowMsg{p}); !ok || cmd != nil || p.st != want {
			t.Fatal("sampled after turning off the load")
		}
	})
}
