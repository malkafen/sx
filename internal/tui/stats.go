package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/malkafen/sx/internal/sysstat"
)

// The right end of the tab bar shows the uptime of the focused pane's host
// (of this machine in the host list) and, while stats are on (prefix i),
// its load. Only that pane is sampled, once every statsEvery, or every
// uptimeEvery while the load is off: a local shell reads /proc, an ssh
// session runs one short command over its own ControlMaster.

const (
	statsEvery  = 5 * time.Second
	uptimeEvery = 5 * time.Minute
	sampleWait  = 4 * time.Second
	uptimeTries = 12 // per pane while the load is off
)

type paneStats struct {
	prev  sysstat.Sample
	use   sysstat.Usage
	ok    bool // use holds a sample
	tried bool // sampled at least once
	busy  bool // a sample is being read
	tries int  // samples taken while the load is off
	up    time.Duration
	upAt  time.Time // when up was read; zero: unknown
}

// uptime of the pane's host now, "" when unknown.
func (st *paneStats) uptime() string {
	if st.upAt.IsZero() {
		return ""
	}
	return sysstat.FormatUptime(st.up + time.Since(st.upAt))
}

type uptimeMsg struct{ s string }

// awayMsg says whether sx runs detached; the load is not read meanwhile.
type awayMsg bool
type statsTickMsg struct{ gen int }
type statsNowMsg struct{ p *pane }
type statsMsg struct {
	p   *pane
	smp sysstat.Sample
	err error
}

func readUptime() tea.Msg {
	d, err := sysstat.Uptime()
	if err != nil {
		return uptimeMsg{}
	}
	return uptimeMsg{sysstat.FormatUptime(d)}
}

func (m *model) statsStart() tea.Cmd {
	return m.statsTick()
}

func (m *model) statsTick() tea.Cmd {
	gen := m.statsGen
	return tea.Tick(statsEvery, func(time.Time) tea.Msg { return statsTickMsg{gen} })
}

// toggleStats is prefix i.
func (m *model) toggleStats() tea.Cmd {
	m.stats = !m.stats
	m.statsGen++
	if !m.stats {
		m.setStatus("load: off", false)
		return m.statsTick()
	}
	m.setStatus("load: on", false)
	for _, p := range m.allPanes() {
		p.st = paneStats{up: p.st.up, upAt: p.st.upAt}
	}
	return m.statsTick()
}

func (m *model) statsUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case awayMsg:
		return m.setAway(bool(msg)), true
	case uptimeMsg:
		return m.updateUptime(msg.s), true
	case statsTickMsg:
		if msg.gen != m.statsGen {
			return nil, true
		}
		return tea.Batch(m.periodicSample(), m.statsTick()), true
	case statsNowMsg:
		if m.stats {
			return m.sample(msg.p), true
		}
		return nil, true
	case statsMsg:
		return m.applyStats(msg), true
	}
	return nil, false
}

func (m *model) setAway(away bool) tea.Cmd {
	m.away = away
	if away {
		m.cancelPaste()
		if c := m.conn; c != nil {
			c.prefix, c.typed, c.typedBytes = false, nil, 0
		}
	}
	if p := m.statsPane(); m.stats && p != nil {
		return m.sample(p)
	}
	return nil
}

func (m *model) statsPane() *pane {
	if t := m.tab(); !m.away && t != nil {
		return t.focus
	}
	return nil
}

func (m *model) updateUptime(uptime string) tea.Cmd {
	m.uptime = uptime
	var cmd tea.Cmd
	if p := m.statsPane(); !m.stats && p != nil {
		cmd = m.sample(p) // the uptime alone
	}
	return tea.Batch(cmd, tea.Tick(uptimeEvery, func(time.Time) tea.Msg { return readUptime() }))
}

func (m *model) periodicSample() tea.Cmd {
	p := m.statsPane()
	if p == nil {
		return nil
	}
	if !m.stats {
		// A new session's ControlMaster may take several ticks to become ready.
		if !p.st.upAt.IsZero() || p.st.tries >= uptimeTries {
			return nil
		}
		p.st.tries++
	}
	return m.sample(p)
}

func (m *model) applyStats(msg statsMsg) tea.Cmd {
	st := &msg.p.st
	st.busy = false
	if msg.err != nil {
		st.ok = false
		return nil
	}
	if msg.smp.Uptime > 0 {
		st.up, st.upAt = msg.smp.Uptime, time.Now()
	}
	first := st.prev.CPUTotal == 0
	cpu := st.use.CPU
	st.use = msg.smp.Usage(st.prev)
	if st.use.CPU < 0 && st.ok {
		st.use.CPU = cpu // the counters went back: keep the last value
	}
	st.prev, st.ok = msg.smp, true
	if first && msg.smp.CPUTotal > 0 && m.stats {
		// the CPU needs a second sample: take it soon
		p := msg.p
		return tea.Tick(time.Second, func(time.Time) tea.Msg { return statsNowMsg{p} })
	}
	return nil
}

// statsFocus samples a newly focused pane at once instead of at the next
// tick.
func (m *model) statsFocus() tea.Cmd {
	if t := m.tab(); !m.away && t != nil && t.focus != nil && !t.focus.st.tried {
		return m.sample(t.focus)
	}
	return nil
}

func (m *model) sample(p *pane) tea.Cmd {
	if m.away || p.done || p.closing || p.st.busy || p.s == nil {
		return nil
	}
	p.st.busy, p.st.tried = true, true
	s := p.s
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), sampleWait)
		defer cancel()
		smp, err := s.Sample(ctx)
		return statsMsg{p, smp, err}
	}
}

// infoBar is the load and the uptime, at most room cells wide; the load
// is left out when both do not fit.
func (m *model) infoBar(room int) string {
	up, t := "", m.tab()
	upt := m.uptime
	if t != nil && t.focus != nil {
		upt = t.focus.st.uptime()
	}
	if upt != "" {
		up = stBar.Foreground(uiColor(245, 8)).Render("↑ " + upt + " ")
	}
	if m.stats && t != nil && t.focus != nil && t.focus.st.ok {
		if s := statsLabel(t.focus.st.use) + stBar.Render(" ") + up; lipgloss.Width(s) <= room {
			return s
		}
	}
	if lipgloss.Width(up) <= room {
		return up
	}
	return ""
}

// statsLabel is "cpu 12% mem 43% disk 71%", each value coloured by level;
// unknown values are left out.
func statsLabel(u sysstat.Usage) string {
	name := stBar.Foreground(uiColor(245, 8))
	var parts []string
	for _, x := range []struct {
		label string
		v     float64
	}{{"cpu", u.CPU}, {"mem", u.Mem}, {"disk", u.Disk}} {
		if x.v >= 0 {
			parts = append(parts, name.Render(x.label+" ")+levelStyle(x.v).Render(strconv.Itoa(int(x.v+0.5))+"%"))
		}
	}
	return strings.Join(parts, stBar.Render(" "))
}

// levelStyle colours a use: calm, then yellow from 70 %, red from 90 %.
func levelStyle(v float64) lipgloss.Style {
	switch {
	case v >= 90:
		return stBar.Foreground(uiColor(210, 9))
	case v >= 70:
		return stBar.Foreground(uiColor(222, 11))
	}
	return stBar.Foreground(uiColor(150, 10))
}
