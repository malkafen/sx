package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

func (m *model) pick(t *tab, wide bool) {
	m.picking = &batch{t: t, wide: wide}
	m.switchTab(0)
	m.setStatus("choose a host for the new pane", false)
}

func (m *model) cancelPick() {
	t := m.picking.t
	m.picking = nil
	m.setStatus("", false)
	if i := m.tabIndex(t); i > 0 {
		m.switchTab(i)
	}
}

// vimDir maps prefix h j k l to the arrow they stand for; arrows map to themselves.
var vimDir = map[string]string{
	"h": "left", "j": "down", "k": "up", "l": "right",
	"left": "left", "down": "down", "up": "up", "right": "right",
}

func (m *model) prefixCmd(k tea.KeyPressMsg) tea.Cmd {
	t := m.tab()
	var p *pane
	if t != nil {
		p = t.focus
	}
	panes := t != nil && t.root.p == nil
	switch s := keyName(k); s {
	case "f12":
		if p != nil && !p.done {
			p.passthrough = true
			p.scr.setScroll(false)
			m.setStatus("passthrough on: F12 back", false)
		}
	// the configured prefix may equal the key of a command below: it wins
	case m.prefixKey().Key, "b":
		m.sendPrefix(t, p)
	case "ctrl+s":
		return m.save(true)
	case "[", "pgup":
		startScroll(p, k)
	case "s", "a":
		return m.multiInput(t, p, s)
	default:
		return m.prefixNavigation(t, p, panes, s)
	}
	return nil
}

func (m *model) sendPrefix(t *tab, p *pane) {
	if p != nil && !p.done {
		m.liveInput(t, tea.KeyPressMsg{Text: string(rune(m.prefixKey().Byte))})
	}
}

func startScroll(p *pane, k tea.KeyPressMsg) {
	if p != nil {
		p.scr.setScroll(true)
		if k.String() == "pgup" {
			p.scrollKey(k)
		}
	}
}

func (m *model) prefixNavigation(t *tab, p *pane, panes bool, s string) tea.Cmd {
	switch s {
	case "m", "0":
		m.switchTab(0)
		if m.hasTabs() {
			m.setStatus("enter opens the host in a new tab", false)
		}
	case "n":
		m.stepTab(1)
	case "p", "shift+tab":
		m.stepTab(-1)
	case "left", "right", "up", "down", "h", "j", "k", "l":
		return m.moveFocus(t, panes, s)
	case "ctrl+left", "ctrl+down", "ctrl+up", "ctrl+right", "alt+left", "alt+down", "alt+up", "alt+right", "H", "J", "K", "L":
		m.resizeKey(t, []resize{resizeKeys[s]})
	case "o":
		m.cyclePane(t, panes)
	case "z":
		if panes {
			t.zoom = !t.zoom
			m.relayout(t)
		}
	default:
		return m.prefixTab(t, p, panes, s)
	}
	return nil
}

func (m *model) cyclePane(t *tab, panes bool) {
	if panes {
		ps := t.root.panes()
		for i, x := range ps {
			if x == t.focus {
				t.focus = ps[(i+1)%len(ps)]
				break
			}
		}
		t.zoom = false
		m.relayout(t)
	}
}

func (m *model) prefixTab(t *tab, p *pane, panes bool, s string) tea.Cmd {
	switch s {
	case "d":
		return m.detach()
	case "c":
		return m.open([]app.Request{{Tenant: m.tenant, Local: true}}, nil, false)
	case "%", "\"":
		if t == nil {
			m.setSlip("split a session tab: open a host first")
			return nil
		}
		m.pick(t, s == "%")
	case ";", "tab":
		m.switchTab(m.last)
	case ",":
		if t == nil {
			m.setSlip("the host list cannot be renamed")
			return nil
		}
		return m.renameTab(t)
	case "x":
		return m.closePaneKey(t, p, panes)
	case "&":
		return m.closeTabKey(t)
	default:
		return m.prefixMenuOrNumber(s)
	}
	return nil
}

func (m *model) multiInput(t *tab, p *pane, s string) tea.Cmd {
	if t == nil || len(t.own()) < 2 {
		m.setSlip("multi-input needs a split: " + m.prefixHint() + " % or \"")
		return nil
	}
	if s == "s" && t.isGuest(p) {
		m.setSlip("multi-input: " + p.label() + " is a guest here")
		return nil
	}
	on := !p.sync
	if s == "a" {
		on = t.syncCount() < len(t.own())
		for _, q := range t.own() {
			q.sync = on
		}
	} else {
		p.sync = on
	}
	m.multiInputStatus(t, p)
	return nil
}

func (m *model) multiInputStatus(t *tab, p *pane) {
	n := t.syncCount()
	what := fmt.Sprintf("%d panes", n)
	if n == 1 {
		what = "1 pane"
	}
	switch {
	case n == 0:
		m.setStatus("multi-input off", false)
	case p.sync && !t.isGuest(p):
		m.setStatus("multi-input: "+what, false)
	default:
		m.setStatus("multi-input: "+what+", not this one", false)
	}
}

func (m *model) moveFocus(t *tab, panes bool, s string) tea.Cmd {
	s = vimDir[s]
	if !panes || t.zoom {
		switch s {
		case "right":
			m.stepTab(1)
		case "left":
			m.stepTab(-1)
		}
		return nil
	}
	if q := m.neighbour(t, s); q != nil {
		t.focus = q
	}
	return nil
}

func (m *model) closePaneKey(t *tab, p *pane, panes bool) tea.Cmd {
	if p == nil {
		return nil
	}
	if t.isGuest(p) {
		if m.isPinned(p) {
			m.pinnedSlip(p)
			return nil
		}
		m.hideGuest(t, p)
		return nil
	}
	if p.done {
		return m.closePane(p)
	}
	what := "tab " + t.name
	if panes {
		what = "pane " + p.label()
	}
	m.ov = &confirm{ttl: "close", text: []string{fmt.Sprintf("Close %s and its %s? [y/N]", what, sessionNoun(p))},
		yes: func(m *model) tea.Cmd { return m.endPane(p) }}
	return nil
}

func (m *model) closeTabKey(t *tab) tea.Cmd {
	if t == nil {
		return nil
	}
	owned := t.own()
	noun := sessionNoun(owned...)
	what := "its " + noun
	if n := len(owned); n > 1 {
		what = fmt.Sprintf("its %d %ss", n, noun)
	}
	m.ov = &confirm{ttl: "close tab", text: []string{fmt.Sprintf("Close tab %s and %s? [y/N]", t.name, what)},
		yes: func(m *model) tea.Cmd { return m.endTab(t) }}
	return nil
}

func (m *model) prefixMenuOrNumber(s string) tea.Cmd {
	switch s {
	case "A":
		return m.shareMenu()
	case "g":
		m.guestKey(false)
	case "G":
		m.guestKey(true)
	case "i":
		return m.toggleStats()
	case "w":
		m.ov = m.tabMenu()
	case "t":
		m.ov = m.tenantMenu()
	case "?":
		m.ov = &text{ttl: "keys", lines: helpLines(true, m.prefixKey(), m.via)}
	case "esc", "ctrl+c":
	default:
		m.selectTabNumber(s)
	}
	return nil
}

func (m *model) selectTabNumber(s string) {
	if n, err := strconv.Atoi(s); err == nil && n >= 1 {
		for _, x := range m.tenantTabs() {
			if x.num == n {
				m.switchTab(m.tabIndex(x))
				return
			}
		}
		m.setSlip(fmt.Sprintf("no tab %d", n))
		return
	}
	m.setSlip("no key " + m.prefixKey().Label() + " " + s + " · " + m.prefixHint() + " ? help")
}

func (m *model) renameTab(t *tab) tea.Cmd {
	p := newPrompt("rename tab", "name", false)
	p.in.SetValue(t.name)
	p.in.CursorEnd()
	p.submit = func(m *model, v string) tea.Cmd {
		m.close(p)
		if m.tabIndex(t) < 0 {
			return nil
		}
		if v = strings.TrimSpace(v); v == "" {
			v = t.own()[0].label()
		}
		t.name = v
		m.setStatus("tab renamed to "+v, false)
		return nil
	}
	m.ov = p
	return textinput.Blink
}
