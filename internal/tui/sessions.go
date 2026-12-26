package tui

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

func (m *model) paneOutput(p *pane) tea.Cmd {
	i := m.tabIndex(p.t)
	if i < 0 || p.t.root.find(p) == nil {
		return nil
	}
	w := p.watch()
	if !m.onScreen(p) {
		if m.tab() != p.t {
			p.t.activity = true
		}
		w = p.watchAfter(hiddenDelay)
	}
	return tea.Batch(w, m.copyRemote(p))
}

func (m *model) copyRemote(p *pane) tea.Cmd {
	p.scr.mu.Lock()
	s, at := p.scr.clipboard, p.scr.clipAt
	p.scr.clipboard = ""
	p.scr.mu.Unlock()
	if s != "" && !m.noOSC52 {
		label := p.label()
		return func() tea.Msg {
			ok, err := copyNewer(at, s)
			if !ok {
				return nil
			}
			return copiedMsg{n: utf8.RuneCountInString(s), err: err, label: label}
		}
	}
	return nil
}

// paneExited handles the end of a session shown in a pane: a normal end
// of an interactive session closes the pane, otherwise (a remote command,
// a failure, a dropped connection) the output stays until enter.
func (m *model) paneExited(p *pane) tea.Cmd {
	p.done = true
	r := p.s.Finish()
	cp := m.copyRemote(p)
	if p.closing || (r.Authed && !p.s.HasCommand() && !r.Lost()) {
		return tea.Batch(cp, m.closePane(p))
	}
	if r.Lost() {
		m.setLost(p.label(), r)
	}
	return cp
}

// setLost reports a dropped connection. The status expires: the pane keeps
// the message until it is closed.
func (m *model) setLost(label string, r app.Result) {
	m.setStatus(lostMsg(label, r), true)
	m.brief = true
}

func lostMsg(label string, r app.Result) string {
	msg := label + ": connection lost"
	if why := r.LostWhy(); why != "" {
		msg += " (" + why + ")"
	}
	return msg
}

// closePane removes a pane whose ssh has exited and reports the result;
// the last pane takes its tab with it.
func (m *model) closePane(p *pane) tea.Cmd {
	t := p.t
	if t.root.find(p) == nil {
		return nil
	}
	for _, g := range m.guestTabs(p) {
		m.dropGuest(g, p)
	}
	m.pinned = slices.DeleteFunc(m.pinned, func(x *pane) bool { return x == p })
	ps := t.root.panes()
	next := -1
	for i, x := range ps {
		if x == p {
			next = max(0, i-1)
		}
	}
	t.remove(p)
	close(p.gone)
	p.scr.close()
	empty := len(t.own()) == 0
	if empty {
		m.dropTab(t)
	} else {
		if t.focus == p {
			ps = t.root.panes()
			t.focus = ps[min(next, len(ps)-1)]
		}
		t.zoom = t.zoom && t.root.p == nil
		t.clearStaleSync()
		m.relayout(t)
	}
	return m.reportPaneClose(p, empty)
}

func (m *model) reportPaneClose(p *pane, empty bool) tea.Cmd {
	var cmd tea.Cmd
	if p.s.Restored() {
		p.closing = true // nothing ran: no result to report
	} else {
		cmd = m.connDone(p.s)
	}
	if p.closing {
		name := p.label()
		if empty {
			name = p.t.name
		}
		m.setStatus(name+" closed", false)
	}
	return cmd
}

// endPane asks ssh of a pane to exit; the pane closes when it has.
func (m *model) endPane(p *pane) tea.Cmd {
	p.closing = true
	if p.done {
		return m.closePane(p)
	}
	p.s.Close()
	return nil
}

func (m *model) endTab(t *tab) tea.Cmd {
	var cmds []tea.Cmd
	for _, p := range t.own() {
		cmds = append(cmds, m.endPane(p))
	}
	return tea.Batch(cmds...)
}

func (m *model) liveSessions() int {
	n := 0
	for _, p := range m.allPanes() {
		if !p.done {
			n++
		}
	}
	return n
}

func (m *model) quit() tea.Cmd {
	n := m.liveSessions()
	if n == 0 {
		return tea.Quit
	}
	s := "s are"
	if n == 1 {
		s = " is"
	}
	m.ov = &confirm{ttl: "quit", text: []string{fmt.Sprintf("%d ssh session%s open. Close and quit? [y/N]", n, s)},
		yes: func(m *model) tea.Cmd { return tea.Quit }} // shutdown closes them
	return nil
}

// shutdown ends all sessions after the program has stopped, so that new
// addresses are still saved and history is written. A login in progress is
// cancelled, so its ssh does not outlive sx and its askpass socket and log
// are removed.
func (m *model) shutdown() {
	if m.shareSrv != nil {
		m.shareSrv.Close()
	}
	var ss []*app.Session
	for _, p := range m.allPanes() {
		p.s.Close()
		ss = append(ss, p.s)
	}
	if c := m.conn; c != nil && m.paneOf(c) == nil {
		c.abort()
		if c.s != nil {
			ss = append(ss, c.s)
		} else {
			// Wait for a background password probe to reap its children before sx exits.
			c.probe.Lock()
			c.probe.Unlock()
		}
	}
	deadline := time.After(3 * time.Second)
	for _, s := range ss {
		res := make(chan struct{})
		go func() { s.Finish(); close(res) }()
		select {
		case <-res:
		case <-deadline:
			return
		}
	}
}

// sessionKey sends a key to the focused pane of tab t, and to every sync
// pane of the tab when the focused one is sync.
func (m *model) sessionKey(t *tab, k tea.KeyMsg) tea.Cmd {
	p := t.focus
	if p == nil {
		return nil
	}
	if on, _, _, _ := p.scr.scrollPos(); on && (!p.passthrough || p.done) {
		var send bool
		k, send = p.scrollInput(k)
		if !send {
			return nil
		}
	}
	if !p.done {
		for _, q := range t.targets() {
			q.scr.key(k)
		}
		return nil
	}
	switch qwerty(k).String() {
	case "enter", "esc", "q", " ":
		return m.closePane(p)
	case "r":
		return m.reconnect(p)
	}
	return nil
}

func (p *pane) scrollInput(k tea.KeyMsg) (rest tea.KeyMsg, send bool) {
	if k.Type != tea.KeyRunes || k.Paste || k.Alt {
		p.scrollKey(k)
		return k, false
	}
	for len(k.Runes) > 0 {
		first := k
		first.Runes, k.Runes = k.Runes[:1], k.Runes[1:]
		if p.scrollKey(qwerty(first)) {
			break
		}
	}
	return k, !p.done && len(k.Runes) > 0
}
