package tui

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/share"
)

// syncShares gives every share its panes as they are now and ends those
// whose pane or tab has closed.
func (m *model) syncShares() tea.Cmd {
	for _, a := range slices.Clone(m.shares) {
		ps := m.sharedPanes(a)
		if len(ps) == 0 {
			m.stopShare(a, " (closed)")
			continue
		}
		a.syncPanes(ps)
	}
	if info, ok := m.ov.(*shareInfo); ok && !slices.Contains(m.shares, info.a) {
		m.close(info)
		m.hold = nil
		return tea.EnableMouseCellMotion
	}
	return nil
}

func (m *model) sharedPanes(a *agentShare) []*pane {
	if m.tabIndex(a.t) < 0 || a.t.root == nil {
		return nil
	}
	if a.p == nil {
		return a.t.own()
	}
	if a.t.root.find(a.p) == nil {
		return nil
	}
	return []*pane{a.p}
}

func (a *agentShare) syncPanes(ps []*pane) {
	out := make([]share.Pane, 0, len(ps))
	for _, p := range ps {
		id, ok := a.ids[p]
		if !ok {
			a.next++
			id = a.next
			a.ids[p] = id
			a.sources[p] = p.scr.share(a.paused)
		}
		out = append(out, share.Pane{ID: id, Host: p.label(), Tab: fmt.Sprintf("%d %s", a.t.num, a.t.name),
			State: paneState(p), Src: a.sources[p]})
	}
	for p := range a.ids {
		if !slices.Contains(ps, p) {
			delete(a.ids, p)
			a.sources[p].release()
			delete(a.sources, p)
		}
	}

	if w := a.what(); w != a.was || !samePanes(out, a.last) {
		a.sh.SetPanes(w, out)
		a.last, a.was = out, w
	}
}

func samePanes(a, b []share.Pane) bool {
	return slices.EqualFunc(a, b, func(x, y share.Pane) bool {
		return x.ID == y.ID && x.Host == y.Host && x.Tab == y.Tab && x.State == y.State && x.Src == y.Src
	})
}

// shareReplace keeps a reconnected pane shared under its id.
func (m *model) shareReplace(old, p *pane) {
	for _, a := range m.shares {
		if a.p == old {
			a.p = p
		}
		if id, ok := a.ids[old]; ok {
			a.ids[p] = id
			delete(a.ids, old)
			a.sources[old].release()
			delete(a.sources, old)
			a.sources[p] = p.scr.share(a.paused)
		}
	}
}

func paneState(p *pane) string {
	switch {
	case !p.done:
		return "live"
	case p.s.Restored():
		return "not connected"
	}
	return "exited"
}
