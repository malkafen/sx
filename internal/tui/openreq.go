package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

type startMsg struct{}

func (m *model) startTarget() tea.Cmd {
	if m.start.Target == "" {
		return nil
	}
	o := m.start
	m.start.Target = ""
	if o.Tenant != "" && o.Tenant != m.tenant && app.TenantExists(o.Tenant) {
		m.enterTenant(o.Tenant) // a failed reconnect of a restore may have left another one
	}
	if names, missing := app.Suggestions(o.Target, o.Name, m.all); missing {
		m.setStatus(fmt.Sprintf("host %q not found; use user@%s for a new address", o.Target, o.Target), true)
		if o.Preset != "" && len(names) > 0 {
			u := &menu{ttl: "connect with @" + o.Preset}
			for _, name := range names {
				u.items = append(u.items, menuItem{name, func(m *model) tea.Cmd {
					return m.connect(app.Request{Tenant: m.tenant, Target: name, Preset: o.Preset, Args: o.Args, Groups: o.Groups})
				}})
			}
			m.ov = u
			return nil
		}
		m.showFilter(o.Target)
		return nil
	}
	return m.connect(app.Request{Tenant: m.tenant, Target: o.Target, SavedOnly: o.Name == "" && !app.ExplicitAddress(o.Target), Preset: o.Preset, Args: o.Args, Name: o.Name, Groups: o.Groups})
}

// openRequest shows what a later sx command line asked for: its tenant,
// filter and target, as at the start. During a restore and while earlier
// requests wait it waits in line, see nextOpen.
func (m *model) openRequest(o Options) tea.Cmd {
	if m.restoring() || m.openWait || len(m.opens) > 0 || m.ov != nil || m.conn != nil {
		m.opens = append(m.opens, o)
		m.openWait = true
		return m.nextOpen()
	}
	return m.openNow(o)
}

func (m *model) openNow(o Options) tea.Cmd {
	if m.ov != nil {
		m.setStatus("sx "+o.Target+": close the open window first", true)
		return nil
	}
	if o.Tenant != "" && o.Tenant != m.tenant {
		if !app.TenantExists(o.Tenant) {
			tenant := o.Tenant
			m.ov = &confirm{
				ttl:  "new tenant",
				text: []string{fmt.Sprintf("Tenant %q does not exist. Create it? [y/N]", tenant)},
				yes: func(m *model) tea.Cmd {
					if err := app.CreateTenant(tenant); err != nil {
						m.setStatus(err.Error(), true)
						return nil
					}
					m.enterTenant(tenant)
					m.setStatus("created tenant "+tenant, false)
					return m.openNow(o)
				},
			}
			return nil
		}
		m.enterTenant(o.Tenant)
	}
	if o.Filter != "" {
		m.showFilter(o.Filter)
	} else if o.Target == "" {
		m.switchTab(0)
	}
	m.start = o
	return m.startTarget()
}

func (m *model) showFilter(q string) {
	m.switchTab(0)
	m.filter.SetValue(q)
	m.search(false)
	m.cur, m.top = 0, 0
	m.apply()
}
