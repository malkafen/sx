package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

// Tabs: the host list is tab 0; every logged-in ssh session gets its own
// tab with a virtual terminal. Keys go to the session of the active tab,
// except after the prefix (config.yaml prefix, default ctrl+b) which starts
// a tab command. A tab belongs to the tenant it was opened in: the tab bar,
// tab keys and numbers show the tabs of the current tenant only, the others
// keep running unseen; the tab menu lists the tabs of all tenants.

type tab struct {
	name     string
	tenant   string
	num      int // shown in the bar; stable while the tab lives, lowest free number of its tenant
	root     *node
	focus    *pane
	zoom     bool // only the focused pane is shown
	activity bool // output while the tab was not shown
}

// tab returns the active session tab, nil for the host list.
func (m *model) tab() *tab {
	if m.active > 0 && m.active <= len(m.tabs) {
		return m.tabs[m.active-1]
	}
	return nil
}

func (m *model) syncFocus() {
	var next *pane
	if t := m.tab(); t != nil && m.ov == nil && !m.blurred && t.focus != nil && t.focus.scr != nil {
		next = t.focus
	}
	if next == m.focused {
		return
	}
	if m.focused != nil {
		for _, t := range m.tabs {
			if t.root.find(m.focused) != nil {
				m.focused.scr.focus(false)
				break
			}
		}
	}
	m.focused = next
	if next != nil {
		next.scr.focus(true)
	}
}

func (m *model) tenantTabs() []*tab {
	return tabsOf(m.tabs, m.tenant)
}

func tabsOf(tabs []*tab, tenant string) []*tab {
	var out []*tab
	for _, t := range tabs {
		if t.tenant == tenant {
			out = append(out, t)
		}
	}
	return out
}

// tabsUsing counts the tabs of tenant and those with a pane of its hosts.
func (m *model) tabsUsing(tenant string) int {
	n := 0
	for _, t := range m.tabs {
		if t.tenant == tenant || slices.ContainsFunc(t.own(), func(p *pane) bool { return p.s.Tenant() == tenant }) {
			n++
		}
	}
	return n
}

func (m *model) hasTabs() bool { return len(m.tenantTabs()) > 0 }

// stepTab shows the next (d = 1) or previous (d = -1) tab of the current
// tenant, the host list between the last and the first.
func (m *model) stepTab(d int) {
	order := []int{0}
	for _, t := range m.tenantTabs() {
		order = append(order, m.tabIndex(t))
	}
	pos := max(0, slices.Index(order, m.active))
	m.switchTab(order[(pos+d+len(order))%len(order)])
}

// nextTabNum is the lowest number ≥ 1 not used by a live tab of tenant.
func (m *model) nextTabNum(tenant string) int {
	used := make(map[int]bool, len(m.tabs))
	for _, t := range tabsOf(m.tabs, tenant) {
		used[t.num] = true
	}
	for n := 1; ; n++ {
		if !used[n] {
			return n
		}
	}
}

// insertTab adds t keeping the tabs of each tenant ordered by num, fixing
// up m.active and m.last when the insertion shifts the tab they point at.
func (m *model) insertTab(t *tab) {
	pos := len(m.tabs)
	for i, x := range m.tabs {
		if x.tenant == t.tenant && x.num > t.num {
			pos = i
			break
		}
	}
	m.tabs = append(m.tabs, nil)
	copy(m.tabs[pos+1:], m.tabs[pos:])
	m.tabs[pos] = t
	if pos < m.active {
		m.active++
	}
	if pos < m.last {
		m.last++
	}
}

func (m *model) tabIndex(t *tab) int {
	for i, x := range m.tabs {
		if x == t {
			return i + 1
		}
	}
	return -1
}

func (m *model) paneOf(c *connecting) *pane {
	for _, t := range m.tabs {
		for _, p := range t.root.panes() {
			if p.c == c {
				return p
			}
		}
	}
	return nil
}

func (m *model) allPanes() []*pane {
	var out []*pane
	for _, t := range m.tabs {
		out = append(out, t.own()...)
	}
	return out
}

// switchTab makes tab i (0 = host list) active; a tab of another tenant
// enters that tenant first. The tab it leaves becomes the last one, also
// when it belongs to the tenant left.
func (m *model) switchTab(i int) {
	if i < 0 || i > len(m.tabs) || i == m.active {
		return
	}
	if i > 0 && m.picking != nil {
		m.picking = nil
		m.setStatus("", false)
	}
	prev := m.active
	if i > 0 && m.tabs[i-1].tenant != m.tenant {
		m.enterTenant(m.tabs[i-1].tenant)
	}
	m.last, m.active = prev, i
	m.relayoutShown()
	m.markSeen()
}

func (m *model) relayoutShown() {
	if t := m.tab(); t != nil && t.roams() && m.relayout(t) {
		return
	}
	m.hold = nil
}

func (m *model) markSeen() {
	t := m.tab()
	if t == nil {
		return
	}
	t.activity = false
	for _, p := range t.root.panes() {
		select {
		case p.shown <- struct{}{}:
		default:
		}
	}
	m.seen = append(slices.DeleteFunc(m.seen, func(x *tab) bool { return x == t }), t)
}

func (m *model) lastSeenTab() int {
	for _, t := range slices.Backward(m.seen) {
		if t.tenant == m.tenant {
			return m.tabIndex(t)
		}
	}
	return 0
}

// afterClose is the tab to show when the active tab has been closed (pos is
// where it was in m.tabs): its neighbour of the current tenant, the one on
// the right first, or with close_to_last the tab of the current tenant
// shown before it; 0 (the host list) when the tenant has no tabs left.
func (m *model) afterClose(pos int) int {
	if m.toLast {
		if i := m.lastSeenTab(); i > 0 {
			return i
		}
	}
	for i := pos; i < len(m.tabs); i++ {
		if m.tabs[i].tenant == m.tenant {
			return i + 1
		}
	}
	for i := pos - 1; i >= 0; i-- {
		if m.tabs[i].tenant == m.tenant {
			return i + 1
		}
	}
	return 0
}

// sessionSize is the area for sessions: the whole screen below the tab bar.
func (m *model) sessionSize() (w, h int) { return m.w, max(1, m.h-1) }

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

// failed reports a host that did not connect; a batch of several hosts
// keeps the message for its end, as the next host replaces the status.
func (m *model) failed(msg string) {
	m.setStatus(msg, true)
	if b := m.batch; b != nil && b.n > 1 && !b.keep {
		b.fails = append(b.fails, msg)
	}
}

// reportFails shows what did not connect in a batch of several hosts: one
// failure in the status line, more also in a window, one line each.
func (m *model) reportFails(b *batch) {
	switch n := len(b.fails); {
	case n == 0:
		return
	case n == 1:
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
	if !c.aborted {
		if len(b.reqs) > 0 {
			r := b.reqs[0]
			b.reqs = b.reqs[1:]
			return m.connect(r)
		}
		for len(b.queue) > 0 {
			p := b.queue[0]
			b.queue = b.queue[1:]
			switch {
			case !p.done || m.tabIndex(p.t) <= 0 || p.t.root.find(p) == nil:
				b.n--
			case hostGone(p):
				p.missing = true
			default:
				b.redo = p
				return m.connect(p.s.Retry())
			}
		}
	}
	if b.keep {
		m.setStatus(fmt.Sprintf("%s · %d of %d panes connected", b.what, b.ok, b.n), b.ok < b.n)
		m.brief = true
	}
	m.batch = nil
	m.reportFails(b)
	return m.nextOpen()
}

// batchLabel is "(2/5)" while a batch connects.
func (m *model) batchLabel() string {
	if b := m.batch; b != nil && b.n > 1 {
		return fmt.Sprintf(" (%d/%d)", b.n-len(b.reqs)-len(b.queue), b.n)
	}
	return ""
}

func (m *model) openPane(c *connecting) tea.Cmd {
	p := &pane{s: c.s, c: c, scr: newScreen(m.sessionSize()), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	p.scr.osc52 = !m.noOSC52
	b := m.batch
	if b != nil && b.redo != nil && b.redo.text != nil {
		// a restored pane's saved lines go above the new session's output
		p.scr.resize(b.redo.scr.size())
		_, _ = p.scr.Write(savedText(b.redo.text, b.redo.textAt))
	}
	p.scr.connect(c.s.Attach(p.scr))
	for _, k := range c.typed {
		p.scr.key(k)
	}
	if b != nil && b.redo != nil {
		if old := b.redo; m.tabIndex(old.t) > 0 {
			if n := old.t.root.find(old); n != nil {
				return m.replacePane(old, n, p)
			}
		}
	}
	var t *tab
	if b != nil && b.t != nil && m.tabIndex(b.t) > 0 {
		t = b.t
	}
	if t == nil {
		tn := c.s.Tenant()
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
		m.setStatus(p.label()+": host not found", true)
		return nil
	}
	m.batch = &batch{n: 1, redo: p}
	return m.connect(p.s.Retry())
}

func (m *model) replacePane(old *pane, n *node, p *pane) tea.Cmd {
	t := old.t
	here := m.tab() != nil && m.tab().root.find(old) != nil
	n.p, p.t, p.sync, p.passthrough, p.roams = p, t, old.sync, old.passthrough, old.roams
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
	close(old.gone)
	old.scr.close()
	status, isErr := m.status, m.isErr
	var cmd tea.Cmd
	if !old.s.Restored() {
		cmd = m.connDone(old.s) // the old session's report gives way to the new one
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
	var cmd tea.Cmd
	if p.s.Restored() {
		p.closing = true // nothing ran: no result to report
	} else {
		cmd = m.connDone(p.s)
	}
	if p.closing {
		name := p.label()
		if empty {
			name = t.name
		}
		m.setStatus(name+" closed", false)
	}
	return cmd
}

func (m *model) dropTab(t *tab) {
	i := m.tabIndex(t)
	if i < 0 {
		return
	}
	m.tabs = slices.Delete(m.tabs, i-1, i)
	if m.picking != nil && m.picking.t == t {
		m.cancelPick()
	}
	m.seen = slices.DeleteFunc(m.seen, func(x *tab) bool { return x == t })
	switch {
	case m.last == i:
		m.last = 0 // the tab before it may be another tenant's
	case m.last > i:
		m.last--
	}
	switch {
	case m.active == i:
		m.active = m.afterClose(i - 1)
		m.relayoutShown()
		m.markSeen()
		m.last = 0
		for _, x := range slices.Backward(m.seen[:max(0, len(m.seen)-1)]) {
			if x.tenant == m.tenant {
				m.last = m.tabIndex(x)
				break
			}
		}
	case m.active > i:
		m.active--
	}
	m.renumberTabs()
}

// renumberTabs numbers the tabs of each tenant 1..n in their order when
// renumber_tabs is on.
func (m *model) renumberTabs() {
	if !m.renumber {
		return
	}
	n := map[string]int{}
	for _, t := range m.tabs {
		n[t.tenant]++
		t.num = n[t.tenant]
	}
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
	if c := m.conn; c != nil && c.s != nil && m.paneOf(c) == nil {
		c.s.Cancel()
		ss = append(ss, c.s)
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
		if k.Type != tea.KeyRunes || k.Paste || k.Alt {
			p.scrollKey(k)
			return nil
		}
		for len(k.Runes) > 0 {
			first := k
			first.Runes, k.Runes = k.Runes[:1], k.Runes[1:]
			if p.scrollKey(qwerty(first)) {
				break
			}
		}
		if p.done || len(k.Runes) == 0 {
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

func (m *model) pick(t *tab, wide bool) {
	m.picking = &batch{t: t, wide: wide}
	m.switchTab(0)
	m.setStatus("choose the host for the new pane: enter (space marks several), ! local shell, esc back", false)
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

func (m *model) prefixCmd(k tea.KeyMsg) tea.Cmd {
	t := m.tab()
	var p *pane
	if t != nil {
		p = t.focus
	}
	panes := t != nil && t.root.p == nil
	switch s := k.String(); s {
	case "f12":
		if p != nil && !p.done {
			p.passthrough = true
			p.scr.setScroll(false)
			m.setStatus("passthrough on: F12 back", false)
		}
	case m.prefixKey().Key, "b":
		if p != nil && !p.done {
			for _, q := range t.targets() {
				q.scr.send(string(rune(m.prefixKey().Byte)))
			}
		}
	case "ctrl+s":
		return m.save(true)
	case "[", "pgup":
		if p != nil {
			p.scr.setScroll(true)
			if s == "pgup" {
				p.scrollKey(k)
			}
		}
	case "s", "a":
		return m.multiInput(t, p, s)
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
	case "z":
		if panes {
			t.zoom = !t.zoom
			m.relayout(t)
		}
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
		m.setSlip("multi-input needs panes: split with " + m.prefixHint() + " % or " + m.prefixHint() + " \"")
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
	return nil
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
			m.setSlip(guestName(p) + " is pinned in every tab · " + m.prefixHint() + " G to unpin")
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
	m.ov = &confirm{ttl: "close", text: []string{fmt.Sprintf("Close %s and its ssh session? [y/N]", what)},
		yes: func(m *model) tea.Cmd { return m.endPane(p) }}
	return nil
}

func (m *model) closeTabKey(t *tab) tea.Cmd {
	if t == nil {
		return nil
	}
	n := len(t.own())
	what := "its ssh session"
	if n > 1 {
		what = fmt.Sprintf("its %d ssh sessions", n)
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
		if n, err := strconv.Atoi(s); err == nil && n >= 1 {
			for _, x := range m.tenantTabs() {
				if x.num == n {
					m.switchTab(m.tabIndex(x))
					return nil
				}
			}
			m.setSlip(fmt.Sprintf("no tab %d", n))
			return nil
		}
		m.setSlip("no key " + m.prefixKey().Label() + " " + s + " · " + m.prefixHint() + " ? help")
	}
	return nil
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

// tabMenu is a tree of the tabs of all tenants in alphabetical order, the
// current one marked. A tenant line shows its host list, a tab line shows
// the tab, entering its tenant.
func (m *model) tabMenu() overlay {
	u := &menu{ttl: "tabs"}
	for _, tn := range m.menuTenants() {
		tabs := tabsOf(m.tabs, tn)
		label := "  " + tn
		if tn == m.tenant {
			label = "● " + tn
			u.cur = len(u.items)
		}
		label += " · host list"
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
			if tn != m.tenant {
				m.showTenant(tn)
				m.setStatus("tenant "+tn, false)
			} else {
				m.switchTab(0)
			}
			return nil
		}})
		for i, t := range tabs {
			if t == m.tab() {
				u.cur = len(u.items)
			}
			branch := "├"
			if i == len(tabs)-1 {
				branch = "└"
			}
			label := fmt.Sprintf("  %s %d %s", branch, t.num, t.name)
			if n := len(t.own()); n > 1 {
				label += fmt.Sprintf(" (%d panes)", n)
			}
			switch {
			case t.done() && t.ok():
				label += " ✓"
			case t.done():
				label += " ✗"
			case t.activity:
				label += " •"
			}
			if m.tabShared(t) {
				label += " ◉ AI"
			}
			u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
				if i := m.tabIndex(t); i > 0 {
					m.switchTab(i)
				}
				return nil
			}})
		}
	}
	return u
}

// menuTenants are the tenants of the tab menu in alphabetical order: all
// known tenants, the current one and those of the tabs.
func (m *model) menuTenants() []string {
	out := append([]string{m.tenant}, m.tenants...)
	for _, t := range m.tabs {
		out = append(out, t.tenant)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (m *model) tabBar() string {
	bar, _ := m.layoutTabBar(-1)
	return bar
}

// tabAt is the index (as for switchTab, 0 = host list) of the tab whose
// label in the tab bar holds column x, or -1.
func (m *model) tabAt(x int) int {
	_, hit := m.layoutTabBar(x)
	return hit
}

func (m *model) layoutTabBar(x int) (string, int) {
	right := ansi.Truncate(m.barRight(), m.rightMax(), "…")
	room := max(0, m.w-lipgloss.Width(right))
	parts := m.tabParts()
	tabs := m.tenantTabs()
	first := slices.Index(tabs, m.tab()) + 1
	list := parts[0]
	if first > 0 {
		free := room - lipgloss.Width(parts[first]) - 1
		if first < len(tabs) {
			free-- // leave a cell for the right ellipsis
		}
		list = ansi.Truncate(list, max(0, free), "")
		free -= lipgloss.Width(list)
		for first > 1 {
			free -= lipgloss.Width(parts[first-1]) + 1
			if free < 0 {
				break
			}
			first--
		}
	}

	first = max(1, first)
	sep := stBar.Foreground(lipgloss.Color("240")).Render("│")
	left := list
	if first < len(parts) {
		if first > 1 || list != parts[0] {
			left += stBar.Render("…")
		} else {
			left += sep
		}
		left += strings.Join(parts[first:], sep)
	}
	end := lipgloss.Width(left)
	if end > room {
		left = ansi.Truncate(left, room, "…")
		end = lipgloss.Width(left) - 1 // the ellipsis is not a tab
	}

	hit := -1
	if x >= 0 && x < end {
		col := lipgloss.Width(list)
		if x < col {
			hit = 0
		}
		for i := first; i < len(parts) && x > col; i++ {
			col += 1 + lipgloss.Width(parts[i])
			if x < col {
				hit = m.tabIndex(tabs[i-1])
			}
		}
	}
	gap := stBar.Render(strings.Repeat(" ", room-lipgloss.Width(left)))
	return left + gap + right, hit
}

// rightMax is the width the right end of the tab bar may take: half the
// bar, all but the room of sx and a short tab for a fresh status.
func (m *model) rightMax() int {
	if m.noteShown() {
		return max(0, m.w-12)
	}
	return max(0, m.w/2)
}

// tabParts are the labels of the tab bar, the host list (the tenant) first.
func (m *model) tabParts() []string {
	list := stTabSx.Render(" " + m.tenant + " ")
	if m.active == 0 {
		list = stTabOn.Render(" " + m.tenant + " ")
	}
	parts := []string{list}
	for _, t := range m.tenantTabs() {
		name := t.name
		if t.zoom {
			name += " Z"
		}
		if t.syncCount() > 0 {
			name = "≡" + name
		}
		if m.twofold(t) {
			name = "⧉ " + name
		}
		if t.focus != nil && t.focus.passthrough && !t.focus.done {
			name = "⇣" + name
		}
		mark := ""
		if t.done() {
			mark = "✗"
			if t.ok() {
				mark = "✓"
			}
		}
		label := tabLabel(strconv.Itoa(t.num), name, t == m.tab(), mark, t.activity)
		if m.tabShared(t) {
			label = shareLabel(label, t == m.tab())
		}
		parts = append(parts, label)
	}
	return parts
}

// barRight is the right end of the tab bar: the multi-input mark of the
// focused pane, the prefix icon, scroll position or status, then the load.
// A fresh status takes the place of the load for a while.
func (m *model) barRight() string {
	var right, scroll, passthrough string
	if t := m.tab(); t != nil && t.focus != nil {
		scroll = t.focus.scrollLabel()
		if t.focus.passthrough && !t.focus.done {
			passthrough = "keys → " + t.focus.label() + " · F12 back"
		}
	}
	status := ""
	room := max(0, m.w/2)
	note := m.noteShown()
	if m.status != "" && (m.active > 0 || note) {
		st := stBar.Foreground(lipgloss.Color("187"))
		if m.isErr {
			st = st.Foreground(lipgloss.Color("174"))
		}
		status = st.Render(m.status + " ")
	}
	// the prefix icon, lit while the prefix is armed (the next key is a
	// command)
	right = stBar.Foreground(lipgloss.Color("245")).Render(" ⌨ ")
	if t := m.tab(); t != nil && t.focus != nil && t.focus.sync && !t.isGuest(t.focus) {
		right = stBar.Foreground(lipgloss.Color("179")).Render(" ≡") + right
	}
	share := m.shareMark()
	if g := m.guestMark(); g != "" {
		space := m.rightMax() - lipgloss.Width(share) - lipgloss.Width(right)
		if space > 0 {
			label := ansi.Truncate(" "+g, space, "…")
			right = stBar.Foreground(lipgloss.Color("110")).Render(label) + right
		}
	}
	switch {
	case m.prefix:
		right = strings.Replace(right, stBar.Foreground(lipgloss.Color("245")).Render(" ⌨ "), stTabOn.Render(" ⌨ "), 1)
	case passthrough != "" && note:
		right += status
	case passthrough != "":
		right += stTabOn.Render(" "+passthrough+" ") + status
	case scroll != "":
		if status != "" {
			scroll, _, _ = strings.Cut(scroll, " · ") // without the key hints
			status = stBar.Render(" ") + status
		}
		right += stTabOn.Render(" "+scroll+" ") + status
	case status != "":
		right += status
	}
	right = share + right
	if note {
		return right
	}
	if info := m.infoBar(room - lipgloss.Width(right) - 1); info != "" {
		right += stBar.Render(" ") + info
	}
	return right
}

// noteShown reports whether a fresh status takes the place of the load at
// the right end of the tab bar. In the host list an error and the pick hint
// stay in its status line, which has the room.
func (m *model) noteShown() bool {
	if m.status == "" || !m.hasTabs() || m.ov != nil || m.prefix || m.noteDone >= m.statusGen {
		return false
	}
	return m.active > 0 || (!m.isErr && m.picking == nil)
}

// tabLabel renders one entry of the tab bar; mark is "" (live), "✓" or "✗".
func tabLabel(n, name string, active bool, mark string, activity bool) string {
	s := " " + n + " " + name
	switch {
	case mark != "":
		s += " " + mark
	case activity:
		s += " •"
	}
	s += " "
	switch {
	case active:
		return stTabOn.Render(s)
	case mark != "":
		return stBar.Foreground(lipgloss.Color("243")).Render(s)
	case activity:
		return stBar.Bold(true).Foreground(lipgloss.Color("179")).Render(s)
	}
	return stBar.Render(s)
}

// targets are the live panes that get the keys typed in the focused pane.
func (t *tab) targets() []*pane {
	if !t.focus.sync || t.isGuest(t.focus) {
		return []*pane{t.focus}
	}
	var out []*pane
	for _, q := range t.own() {
		if q.sync && !q.done {
			out = append(out, q)
		}
	}
	return out
}

func (t *tab) syncCount() int {
	n := 0
	for _, q := range t.own() {
		if q.sync {
			n++
		}
	}
	return n
}

// clearStaleSync drops a leftover multi-input mark once a tab is down to a
// single pane; multi-input needs at least two.
func (t *tab) clearStaleSync() {
	if own := t.own(); len(own) == 1 {
		own[0].sync = false
	}
}

// done: every session of the tab has exited.
func (t *tab) done() bool {
	for _, p := range t.own() {
		if !p.done {
			return false
		}
	}
	return true
}

// ok: every exited session of the tab ended successfully (t.done() first).
func (t *tab) ok() bool {
	for _, p := range t.own() {
		if !p.ok() {
			return false
		}
	}
	return true
}
