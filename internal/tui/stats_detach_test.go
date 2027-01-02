package tui

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/sysstat"
)

func TestStatsFollowUpAfterDetach(t *testing.T) {
	s, err := app.Prepare(app.Request{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p := &pane{s: s, st: paneStats{busy: true, tried: true}}
		m := &model{stats: true, tabs: []*tab{{focus: p}}, active: 1}
		start := time.Now()
		_, next := m.Update(statsMsg{p: p, smp: sysstat.Sample{CPUTotal: 8}})
		if next == nil || p.st.busy {
			t.Fatal("first sample did not schedule a follow-up")
		}
		before := p.st
		m.Update(awayMsg(true))
		msg := next()
		if msg != (statsNowMsg{p}) || time.Since(start) != time.Second {
			t.Fatalf("follow-up %T after %v", msg, time.Since(start))
		}
		if _, cmd := m.Update(msg); cmd != nil || !m.away || p.st != before {
			t.Fatalf("detached follow-up: command %t, away %t, busy %t", cmd != nil, m.away, p.st.busy)
		}
		if _, cmd := m.Update(awayMsg(false)); cmd == nil || !p.st.busy {
			t.Fatal("reattaching did not resume sampling")
		}
	})
}
