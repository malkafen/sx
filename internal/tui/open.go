package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

// batch opens several hosts one after another into the panes of one tab,
// or reconnects exited panes one after another.
type batch struct {
	reqs    []app.Request
	n       int      // number of hosts
	t       *tab     // target tab; nil: a new tab for the first one
	wide    bool     // split direction for a single host into t
	redo    *pane    // reconnect: the new session takes the place of this pane
	queue   []*pane  // panes to reconnect after redo
	keep    bool     // a restore: reconnects do not change the shown tab
	ok      int      // keep: panes connected so far
	what    string   // keep: "restored 2 tabs", the start of the final status
	fails   []string // "host: reason" of the hosts that did not connect
	guestOf *tab     // the new tab's pane is shown as a guest in this tab
	pin     bool     // the new tab's pane is pinned in every tab
}

func (m *model) retryError(msg string) bool {
	b := m.batch
	if b == nil || b.redo == nil {
		return false
	}
	b.fails = append(b.fails, msg)
	return true
}

// failed reports a host that did not connect; a batch of several hosts
// keeps the message for its end, as the next host replaces the status.
func (m *model) failed(msg string) {
	if m.retryError(msg) {
		return
	}
	m.setStatus(msg, true)
	if b := m.batch; b != nil && b.n > 1 && !b.keep {
		b.fails = append(b.fails, msg)
	}
}

// reportFails shows what did not connect in a batch of several hosts: one
// failure in the status line, more also in a window, one line each.
func (m *model) reportFails(b *batch) {
	switch n := len(b.fails); n {
	case 0:
		return
	case 1:
		m.setStatus(b.fails[0], true)
		return
	default:
		m.setStatus(fmt.Sprintf("%d of %d hosts not connected", n, b.n), true)
	}
	if m.ov == nil {
		m.ov = &text{ttl: "not connected", lines: b.fails}
	}
}

// open connects to the hosts; into tab t (split of its focused pane) or,
// for t == nil, a new tab. Several hosts are tiled in one tab.
func (m *model) open(reqs []app.Request, t *tab, wide bool) tea.Cmd {
	if len(reqs) == 0 {
		return nil
	}
	m.batch = &batch{reqs: reqs[1:], n: len(reqs), t: t, wide: wide}
	return m.connect(reqs[0])
}

// connEnded starts the next host or reconnect of a batch after a login has
// ended; panes whose tab was closed meanwhile are skipped, a pane whose
// saved host is gone stays. Then the next queued open request follows.
func (m *model) connEnded(c *connecting) tea.Cmd {
	b := m.batch
	if b == nil {
		return m.nextOpen()
	}
	var notice tea.Cmd
	if b.redo != nil && len(b.fails) > 0 {
		notice = b.redo.showFailure(b.fails[0])
		b.fails = nil
	}
	if !c.aborted {
		if len(b.reqs) > 0 {
			r := b.reqs[0]
			b.reqs = b.reqs[1:]
			return m.connect(r)
		}
		if p := m.nextReconnect(b); p != nil {
			b.redo = p
			return tea.Batch(notice, m.connect(p.s.Retry()))
		}
	}
	if b.keep {
		m.restoreStatus(fmt.Sprintf("%s · %d of %d panes connected", b.what, b.ok, b.n), b.ok < b.n)
		m.brief = m.currentWarning == ""
	}
	m.batch = nil
	m.reportFails(b)
	return tea.Batch(notice, m.nextOpen())
}

func (m *model) nextReconnect(b *batch) *pane {
	for len(b.queue) > 0 {
		p := b.queue[0]
		b.queue = b.queue[1:]
		switch {
		case !p.done || m.tabIndex(p.t) <= 0 || p.t.root.find(p) == nil:
			b.n--
		case hostGone(p):
			p.missing = true
		default:
			return p
		}
	}
	return nil
}

// batchLabel is "(2/5)" while a batch connects.
func (m *model) batchLabel() string {
	if b := m.batch; b != nil && b.n > 1 {
		return fmt.Sprintf(" (%d/%d)", b.n-len(b.reqs)-len(b.queue), b.n)
	}
	return ""
}

func (m *model) openPane(c *connecting) tea.Cmd {
	b := m.batch
	p := m.attachPane(c, b)
	if n := m.reconnectNode(b); n != nil {
		return m.replacePane(b.redo, n, p)
	}
	t := m.placePane(p, b)
	t.focus = p
	m.switchTab(m.tabIndex(t))
	m.relayout(t)
	if g := b.guestTab(); g != nil && g != t && m.tabIndex(g) > 0 && len(g.own()) > 0 {
		m.switchTab(m.tabIndex(g))
		m.addGuest(g, p)
	}
	if b != nil && b.pin {
		m.pinGuest(p)
	}
	return p.watch()
}

func (m *model) attachPane(c *connecting, b *batch) *pane {
	p := &pane{s: c.s, c: c, scr: newScreen(m.sessionSize()), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	p.scr.osc52 = !m.noOSC52
	if b != nil && b.redo != nil && b.redo.text != nil {
		// a restored pane's saved lines go above the new session's output
		p.scr.resize(b.redo.scr.size())
		_, _ = p.scr.Write(savedText(b.redo.text, b.redo.textAt))
	}
	p.scr.connect(c.s.Attach(p.scr))
	m.replayTypeAhead(c, p.scr)
	return p
}

func (m *model) replayTypeAhead(c *connecting, s *screen) {
	defer c.clearTypeAhead()
	if c.typedErr == loginPasteLost {
		m.setStatus(loginPasteLost, true)
		return
	}
	if m.bracket != nil && m.bracket.owner == c {
		m.setStatus("login completed during paste, queued input skipped", true)
		return
	}
	if len(c.typed) == 0 {
		return
	}
	// A skipped entry during login can leave Enter after an incomplete command.
	if c.typedErr == "" && s.replay(c.typed) {
		return
	}
	warning := "pane input full, queued input skipped"
	if _, paste := c.typed[0].(tea.PasteMsg); paste && len(c.typed) == 1 && c.typedErr == "" {
		warning = "pane input full, paste skipped"
	}
	m.setStatus(warning, true)
}

func (m *model) reconnectNode(b *batch) *node {
	if b == nil || b.redo == nil || m.tabIndex(b.redo.t) <= 0 {
		return nil
	}
	return b.redo.t.root.find(b.redo)
}

func (m *model) placePane(p *pane, b *batch) *tab {
	var t *tab
	if b != nil && b.t != nil && m.tabIndex(b.t) > 0 {
		t = b.t
	}
	if t == nil {
		tn := p.s.Tenant()
		t = &tab{name: p.label(), tenant: tn, root: &node{p: p}, num: m.nextTabNum(tn)}
		p.t = t
		m.insertTab(t)
		m.addPinnedGuests(t)
		if b != nil {
			b.t = t
		}
	} else {
		if t.focus == nil || t.root.find(t.focus) == nil {
			ps := t.root.panes()
			t.focus = ps[len(ps)-1]
		}
		t.split(t.splitAt(), p, b.wide)
		if b.n > 1 {
			t.tile()
		}
		t.zoom = false
	}
	return t
}

func (b *batch) guestTab() *tab {
	if b == nil {
		return nil
	}
	return b.guestOf
}

// reconnect connects again to the host of a pane whose ssh has exited;
// after the login the new session takes the pane's place.
func (m *model) reconnect(p *pane) tea.Cmd {
	if m.conn != nil || m.batch != nil {
		return nil
	}
	if p.missing = hostGone(p); p.missing {
		return p.showFailure(p.label() + ": host not found")
	}
	m.batch = &batch{n: 1, redo: p}
	return m.connect(p.s.Retry())
}

func (m *model) replacePane(old *pane, n *node, p *pane) tea.Cmd {
	t := old.t
	here := m.tab() != nil && m.tab().root.find(old) != nil
	n.p, p.t, p.sync, p.passthrough, p.roams = p, t, old.sync, old.passthrough, old.roams
	m.replacePaneRefs(old, p)
	close(old.gone)
	old.scr.close()
	status, isErr := m.status, m.isErr
	var cmd tea.Cmd
	if !old.s.Restored() {
		cmd = m.paneDone(old)
	}
	// a restore reports once at its end, see connEnded
	if b := m.batch; b != nil && b.keep {
		b.ok++
	} else {
		if status == "" {
			status, isErr = p.label()+" reconnected", false
		}
		if !here {
			m.switchTab(m.tabIndex(t))
		}
	}
	m.setStatus(status, isErr)
	m.relayout(t)
	if cur := m.tab(); cur != nil && cur != t {
		m.relayout(cur)
	}
	return tea.Batch(cmd, p.watch())
}

func (m *model) replacePaneRefs(old, p *pane) {
	t := old.t
	m.shareReplace(old, p)
	if t.focus == old {
		t.focus = p
	}
	for _, g := range m.tabs {
		if x := g.root.find(old); g != t && x != nil {
			x.p = p
			if g.focus == old {
				g.focus = p
			}
		}
	}
	if m.guest == old {
		m.guest = p
	}
	for i, x := range m.pinned {
		if x == old {
			m.pinned[i] = p
		}
	}
}
