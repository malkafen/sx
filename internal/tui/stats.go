package tui

import (
	"context"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/malkafen/sx/internal/sysstat"
)

// The right end of the tab bar shows the uptime of this machine and, while
// stats are on (prefix i), the load of the focused pane's host. Only that
// pane is sampled, once every statsEvery: a local shell reads /proc, an ssh
// session runs one short command over its own ControlMaster.

const (
	statsEvery  = 5 * time.Second
	uptimeEvery = 5 * time.Minute
	sampleWait  = 4 * time.Second
)

// paneStats is the load of a pane's host.
type paneStats struct {
	prev  sysstat.Sample
	use   sysstat.Usage
	ok    bool // use holds a sample
	tried bool // sampled at least once
	busy  bool // a sample is being read
}

type uptimeMsg struct{ s string }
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
	if !m.stats {
		return nil
	}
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
		return nil
	}
	m.setStatus("load: on", false)
	for _, p := range m.allPanes() {
		p.st = paneStats{}
	}
	return m.statsTick()
}

// statsUpdate handles the messages of this file.
func (m *model) statsUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case uptimeMsg:
		m.uptime = msg.s
		return tea.Tick(uptimeEvery, func(time.Time) tea.Msg { return readUptime() }), true
	case statsTickMsg:
		if msg.gen != m.statsGen || !m.stats {
			return nil, true
		}
		var cmd tea.Cmd
		if t := m.tab(); t != nil && t.focus != nil {
			cmd = m.sample(t.focus)
		}
		return tea.Batch(cmd, m.statsTick()), true
	case statsNowMsg:
		if m.stats {
			return m.sample(msg.p), true
		}
		return nil, true
	case statsMsg:
		st := &msg.p.st
		st.busy = false
		if msg.err != nil {
			st.ok = false
			return nil, true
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
			return tea.Tick(time.Second, func(time.Time) tea.Msg { return statsNowMsg{p} }), true
		}
		return nil, true
	}
	return nil, false
}

// statsFocus samples a newly focused pane at once instead of at the next
// tick.
func (m *model) statsFocus() tea.Cmd {
	if !m.stats {
		return nil
	}
	if t := m.tab(); t != nil && t.focus != nil && !t.focus.st.tried {
		return m.sample(t.focus)
	}
	return nil
}

func (m *model) sample(p *pane) tea.Cmd {
	if p.done || p.closing || p.st.busy || p.s == nil {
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
	up := ""
	if m.uptime != "" {
		up = stBar.Foreground(lipgloss.Color("245")).Render("↑ " + m.uptime + " ")
	}
	if t := m.tab(); m.stats && t != nil && t.focus != nil && t.focus.st.ok {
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
	name := stBar.Foreground(lipgloss.Color("245"))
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
		return stBar.Foreground(lipgloss.Color("210"))
	case v >= 70:
		return stBar.Foreground(lipgloss.Color("222"))
	}
	return stBar.Foreground(lipgloss.Color("150"))
}
