package tui

import (
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

// enter connects to the marked hosts, the selected host or the address
// in the filter; in the pick mode into a new pane of the tab.
func (m *model) enter() tea.Cmd {
	return m.openSelection(m.marked)
}

func (m *model) openSelection(marks []string) tea.Cmd {
	m.retype = ""
	reqs, err := m.selectionRequests(marks)
	if err != nil {
		m.setErr(err)
		return nil
	}
	if len(reqs) == 0 || !m.pinSelection(reqs, len(marks) > 0) {
		return nil
	}
	if !reqs[0].SavedOnly {
		m.retype = m.filter.Value()
	}
	m.clearFilter(reqs[0].Target)
	var t *tab
	wide := false
	if pk := m.picking; pk != nil {
		m.picking = nil
		m.setStatus("", false)
		if m.tabIndex(pk.t) > 0 {
			t, wide = pk.t, pk.wide
		}
	}
	return m.open(reqs, t, wide)
}

func (m *model) selectionRequests(marks []string) ([]app.Request, error) {
	if len(marks) > 0 {
		var reqs []app.Request
		for _, name := range marks {
			reqs = append(reqs, app.Request{Tenant: m.tenant, Target: name, SavedOnly: true})
		}
		return reqs, nil
	}
	r := m.target()
	if r == nil {
		return nil, nil
	}
	if !r.SavedOnly {
		parts, err := r.SplitLine(r.Args)
		if err != nil {
			return nil, err
		}
		r.Name, r.Groups, r.Args = parts.Name, parts.Groups, parts.Rest
	}
	return []app.Request{*r}, nil
}

func (m *model) pinSelection(reqs []app.Request, marked bool) bool {
	changed, err := app.PinList(reqs, m.listCfg)
	if err != nil && changed == nil {
		m.setErr(err)
		return false
	}
	if marked {
		m.marked = nil
	}
	if err == nil {
		return true
	}
	m.refreshSelection(changed, err)
	return false
}

func (m *model) refreshSelection(cfg *config.HostsFile, err error) {
	name := ""
	if h := m.selected(); h != nil {
		name = h.Name
	}
	m.tenants = app.Tenants()
	m.setHostList(name, hostRename{}, cfg)
	if h := m.selected(); !m.typing && name != "" && (h == nil || h.Name != name) {
		m.clearFilter(name)
	}
	m.setErr(err)
}

// openLocal opens a local shell: in a new tab, or in the pick mode as a
// new pane of that tab.
func (m *model) openLocal() tea.Cmd {
	var t *tab
	wide := false
	if pk := m.picking; pk != nil {
		m.picking = nil
		m.setStatus("", false)
		if m.tabIndex(pk.t) > 0 {
			t, wide = pk.t, pk.wide
		}
	}
	return m.open([]app.Request{{Tenant: m.tenant, Local: true}}, t, wide)
}

// target is the selected host or the address in the filter.
func (m *model) target() *app.Request {
	if m.searchConnects() {
		fields := strings.Fields(m.filter.Value())
		return &app.Request{Tenant: m.tenant, Target: fields[0], Args: fields[1:]}
	}
	if h := m.selected(); h != nil {
		return &app.Request{Tenant: m.tenant, Target: h.Name, SavedOnly: true}
	}
	return nil
}

func (m *model) toggleMark(name string) {
	for i, x := range m.marked {
		if x == name {
			m.marked = append(m.marked[:i], m.marked[i+1:]...)
			return
		}
	}
	m.marked = append(m.marked, name)
}

// yank puts a copy of h into the register that p pastes from.
func (m *model) yank(h config.Host) {
	h.Groups = slices.Clone(h.Groups)
	h.Options = maps.Clone(h.Options)
	m.yanked = &h
}

// paste adds the yanked host to the current tenant under a free name; the
// stored password is not copied.
func (m *model) paste() tea.Cmd {
	if m.yanked == nil {
		m.setStatus("nothing to paste: yy copies the selected host", true)
		return nil
	}
	cfg, err := config.LoadHosts(m.tenant)
	if err != nil {
		m.setErr(err)
		return nil
	}
	h := *m.yanked
	if cfg.Find(h.Name) != nil {
		h.Name = cfg.FreeName(h.Name)
	}
	err = app.AddHostToList(m.tenant, h, m.listCfg)
	if err != nil && !app.IsWarning(err) {
		m.setErr(err)
		return nil
	}
	if m.reload(h.Name) != nil {
		return nil
	}
	if selected := m.selected(); selected == nil || selected.Name != h.Name {
		m.clearFilter(h.Name)
	}
	m.setStatus("pasted "+h.Name, false)
	if err != nil {
		m.setErr(err)
	}
	return nil
}

func (m *model) isMarked(name string) bool {
	for _, x := range m.marked {
		if x == name {
			return true
		}
	}
	return false
}
