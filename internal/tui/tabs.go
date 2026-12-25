package tui

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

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
