package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/resurrect"
)

// Restore: with Options.Restore the tabs and panes are saved (2 s after the
// layout changed, every restore_interval, on prefix ctrl+s and when sx
// stops) and brought back at start. A restored pane shows an exited pane
// with a placeholder session (app.Restored) until a batch of reconnects
// puts a logged-in session in its place.

// saveDelay is how long a changed layout waits before it is saved, so a
// burst of changes is written once.
const saveDelay = 2 * time.Second

type saveDueMsg struct{ gen int }
type saveTickMsg struct{ gen int }
type layoutSavedMsg struct {
	changed bool
	err     error
	manual  bool
}

// saver keeps the writes in the order their snapshots were built: an older
// snapshot whose write comes late is dropped.
type saver struct {
	mu   sync.Mutex
	done int
}

func (sv *saver) save(st *resurrect.Store, snap *resurrect.Snapshot, seq int) (bool, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if seq < sv.done {
		return false, nil
	}
	sv.done = seq
	return st.Save(snap)
}

func (m *model) snapshot() *resurrect.Snapshot {
	snap := &resurrect.Snapshot{Tabs: []resurrect.Tab{}}
	for i, t := range m.tabs {
		root := t.root.ownTree(t, nil)
		if root == nil {
			continue
		}
		if i+1 == m.active {
			snap.Active, snap.ActiveTenant = t.num, t.tenant
		}
		zoom := t.zoom && t.focus != nil && !t.isGuest(t.focus)
		snap.Tabs = append(snap.Tabs, resurrect.Tab{Num: t.num, Name: t.name, Tenant: t.tenant, Zoom: zoom, Root: root.snap(t.focus)})
	}
	return snap
}

func (n *node) snap(focus *pane) *resurrect.Node {
	if n.p != nil {
		return &resurrect.Node{Pane: snapPane(n.p, n.p == focus)}
	}
	return &resurrect.Node{Wide: n.wide, Ratio: n.ratio, A: n.a.snap(focus), B: n.b.snap(focus)}
}

// snapPane is the saved form of a pane: the request it reconnects with.
func snapPane(p *pane, focus bool) *resurrect.Pane {
	r := p.s.Retry()
	return &resurrect.Pane{Tenant: r.Tenant, Preset: r.Preset, Target: r.Target, Args: slices.Clone(r.Args), Name: r.Name, Local: r.Local,
		Saved: p.s.NamedHost(), Command: p.s.HasCommand(), Focus: focus, Sync: p.sync, Passthrough: p.passthrough}
}

// snapshotText is the snapshot to save: with restore_text every pane's last
// lines too. A restored pane keeps its saved lines and their time, not its
// screen's, so they survive restarts unchanged.
func (m *model) snapshotText() *resurrect.Snapshot {
	snap := m.snapshot()
	if m.textLines <= 0 {
		return snap
	}
	i := 0
	for _, t := range m.tabs {
		own := t.own()
		if len(own) == 0 {
			continue
		}
		sps := snap.Tabs[i].Root.Panes()
		for j, p := range own {
			if p.s.Restored() {
				sps[j].Text, sps[j].TextAt = p.text, p.textAt
			} else {
				sps[j].Text = p.scr.tail(m.textLines)
			}
		}
		i++
	}
	return snap
}

// savedText shows saved lines in a screen: the lines, then a dim marker with
// the time they were saved; output written next goes below it.
func savedText(lines []string, at time.Time) []byte {
	return []byte(strings.Join(lines, "\r\n") + "\x1b[m\r\n\x1b[2m── saved " + at.Local().Format("2006-01-02 15:04") + " ──\x1b[m\r\n")
}

// restoredPane is a saved pane as an exited pane with an empty screen; its
// saved lines (with restore_text) are shown by relayout once the window has
// its size, as vt does not reflow a screen that grows later.
func (m *model) restoredPane(sp *resurrect.Pane, saved time.Time) *pane {
	s := app.Restored(app.Request{Tenant: sp.Tenant, Preset: sp.Preset, Target: sp.Target, Args: slices.Clone(sp.Args), Name: sp.Name, Local: sp.Local}, sp.Saved)
	p := &pane{s: s, scr: newScreen(m.sessionSize()), done: true, sync: sp.Sync, passthrough: sp.Passthrough, gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	p.scr.osc52 = !m.noOSC52
	if m.textLines > 0 && len(sp.Text) > 0 {
		p.text, p.textAt, p.textShow = sp.Text, sp.TextAt, true
		if p.textAt.IsZero() {
			p.textAt = saved
		}
	}
	return p
}

func (m *model) restoreNode(sn *resurrect.Node, t *tab, parent *node, saved time.Time) *node {
	n := &node{parent: parent}
	if sn.Pane != nil {
		n.p = m.restoredPane(sn.Pane, saved)
		n.p.t = t
		if sn.Pane.Focus || t.focus == nil {
			t.focus = n.p
		}
		return n
	}
	n.wide, n.ratio = sn.Wide, sn.Ratio
	n.a, n.b = m.restoreNode(sn.A, t, n, saved), m.restoreNode(sn.B, t, n, saved)
	return n
}

// applySnapshot creates the saved tabs with restored panes and returns the
// panes to reconnect: those of the shown tab first, then the other tabs of
// the current tenant by number, then those of the other tenants, each tab's
// left to right, top to bottom. Panes that ran a remote
// command are left for r. The tabs of a tenant that is gone go to the
// current one, renumbered after its own; their addresses and local shells
// connect in the current tenant, their saved hosts stay not found.
func (m *model) applySnapshot(snap *resurrect.Snapshot) []*pane {
	var orphans []*tab
	for _, st := range snap.Tabs {
		t := &tab{name: st.Name, tenant: st.TenantOf(), num: st.Num}
		orphan := t.tenant != m.tenant && !app.TenantExists(t.tenant)
		if orphan {
			for _, sp := range st.Root.Panes() {
				if !sp.Saved {
					sp.Tenant = m.tenant
				}
			}
		}
		t.root = m.restoreNode(st.Root, t, nil, snap.Saved)
		t.zoom = st.Zoom && t.root.p == nil
		if orphan {
			orphans = append(orphans, t)
			continue
		}
		m.insertTab(t)
		m.relayout(t)
		if t.num == snap.Active && (snap.ActiveTenant == "" || t.tenant == snap.ActiveTenant) && t.tenant == m.tenant {
			m.active = m.tabIndex(t)
			m.markSeen()
		}
	}
	for _, t := range orphans {
		t.tenant, t.num = m.tenant, m.nextTabNum(m.tenant)
		m.insertTab(t)
		m.relayout(t)
	}
	m.renumberTabs()
	tabs := slices.Clone(m.tabs)
	away := func(t *tab) int {
		if t.tenant == m.tenant {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(tabs, func(a, b *tab) int { return away(a) - away(b) })
	if t := m.tab(); t != nil {
		tabs = append([]*tab{t}, slices.DeleteFunc(tabs, func(x *tab) bool { return x == t })...)
	}
	var redo []*pane
	for _, t := range tabs {
		for _, p := range t.root.panes() {
			if !p.s.HasCommand() {
				redo = append(redo, p)
			}
		}
	}
	return redo
}

func (m *model) restoreAtStart() {
	snap, err := m.restore.Load()
	switch {
	case errors.Is(err, resurrect.ErrNone):
	case err != nil:
		m.setStatus("not restored: "+err.Error(), true)
	case len(snap.Tabs) > 0 && len(m.tabs) == 0:
		ps := m.applySnapshot(snap)
		what := fmt.Sprintf("restored %d tabs", len(snap.Tabs))
		if len(snap.Tabs) == 1 {
			what = "restored 1 tab"
		}
		m.setStatus(what, false)
		if len(ps) > 0 {
			m.redo = &batch{n: len(ps), queue: ps, keep: true, what: what}
		}
	}
}

// begin reconnects the restored panes one after another, then connects to
// the start target.
func (m *model) begin() tea.Cmd {
	if m.redo == nil {
		return m.nextOpen()
	}
	m.batch, m.redo = m.redo, nil
	return m.connEnded(&connecting{})
}

// restoring: the reconnects of a restore are pending or running; open
// requests wait for them.
func (m *model) restoring() bool { return m.redo != nil || m.batch != nil && m.batch.keep }

// hostGone: a restored pane of a saved host that its tenant no longer has;
// the name is not tried as an address.
func hostGone(p *pane) bool {
	r := p.s.Retry()
	return p.s.Restored() && p.s.NamedHost() && !app.HostExists(r.Tenant, r.Target)
}

// nextOpen opens what waits while nothing connects: the start target, then
// the queued open requests of later sx command lines, one at a time. A
// request that connects nothing (an ambiguous target) lets the next one go.
func (m *model) nextOpen() tea.Cmd {
	for m.redo == nil && m.batch == nil && m.conn == nil {
		if m.ov != nil || len(m.offers) > 0 {
			m.openWait = m.openWait || m.start.Target != "" || len(m.opens) > 0
			return nil
		}
		m.openWait = false
		if m.start.Target != "" {
			if cmd := m.startTarget(); cmd != nil {
				return cmd
			}
			continue
		}
		if len(m.opens) == 0 {
			return nil
		}
		o := m.opens[0]
		m.opens = m.opens[1:]
		cmd := m.openNow(o)
		if m.ov != nil && m.conn == nil {
			m.openWait = true
		}
		if cmd != nil || m.openWait {
			return cmd
		}
	}
	return nil
}

// layoutSig is the signature of the saved layout, to notice a change; the
// panes' text is not part of it.
func (m *model) layoutSig() string {
	b, _ := json.Marshal(m.snapshot())
	return string(b)
}

func (m *model) saveCheck() tea.Cmd {
	if m.restore == nil {
		return nil
	}
	sig := m.layoutSig()
	if sig == m.sig {
		return nil
	}
	m.sig = sig
	m.saveGen++
	gen := m.saveGen
	return tea.Tick(saveDelay, func(time.Time) tea.Msg { return saveDueMsg{gen} })
}

// saveTick is the next periodic save, nil when they are off.
func (m *model) saveTick() tea.Cmd {
	if m.restore == nil || m.every <= 0 {
		return nil
	}
	m.everyGen++
	gen := m.everyGen
	return tea.Tick(m.every, func(time.Time) tea.Msg { return saveTickMsg{gen} })
}

// save writes the layout in the background; every save starts the period
// of the periodic one again.
func (m *model) save(manual bool) tea.Cmd {
	if m.restore == nil {
		if manual {
			m.setSlip("layout saving is off")
		}
		return nil
	}
	st, sv, snap := m.restore, m.saver, m.snapshotText()
	m.saveSeq++
	seq := m.saveSeq
	return tea.Batch(func() tea.Msg {
		changed, err := sv.save(st, snap, seq)
		return layoutSavedMsg{changed, err, manual}
	}, m.saveTick())
}

// saveNow writes the layout at once, when sx stops.
func (m *model) saveNow() error {
	if m.restore == nil {
		return nil
	}
	m.saveSeq++
	_, err := m.saver.save(m.restore, m.snapshotText(), m.saveSeq)
	return err
}

func (m *model) saveUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case saveDueMsg:
		if msg.gen != m.saveGen {
			return nil, true
		}
		return m.save(false), true
	case saveTickMsg:
		if msg.gen != m.everyGen {
			return nil, true
		}
		return m.save(false), true
	case layoutSavedMsg:
		switch {
		case msg.err != nil:
			// a failing background save reports once, not every time
			if e := msg.err.Error(); msg.manual || e != m.saveErr {
				m.saveErr = e
				m.setStatus("layout not saved: "+e, true)
			}
		case msg.manual && msg.changed:
			m.saveErr = ""
			m.setStatus("layout saved", false)
		case msg.manual:
			m.saveErr = ""
			m.setStatus("layout unchanged", false)
		default:
			m.saveErr = ""
		}
		return nil, true
	}
	return nil, false
}
