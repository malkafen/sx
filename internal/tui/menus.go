package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

// deleteConfirm asks to delete host h; with yank the deleted host goes to
// the register, so p puts it back.
func (m *model) deleteConfirm(h *app.HostView, yank bool) overlay {
	tenant, confirmed := m.tenant, *h
	name, host := confirmed.Name, confirmed.Host
	return &confirm{ttl: "delete", text: []string{fmt.Sprintf("Delete host %s (%s)? [y/N]", name, app.Addr(&host))},
		yes: func(m *model) tea.Cmd {
			err := app.RemoveHostIfUnchanged(tenant, confirmed)
			if err != nil && !app.IsWarning(err) {
				m.reloadForReview(name)
				m.setErr(err)
				return nil
			}
			m.search(false)
			m.marked = slices.DeleteFunc(m.marked, func(x string) bool { return x == name })
			if yank {
				m.yank(confirmed.Stored)
			}
			m.setStatus("deleted "+name, false)
			if err != nil {
				m.setErr(err)
			}
			m.reload("")
			return m.prune()
		}}
}

// prune drops stored passwords of deleted hosts and tenants if the master
// password is known; otherwise this happens on the next vault change.
func (m *model) prune() tea.Cmd {
	if m.master == "" || !app.VaultExists() {
		return nil
	}
	master := m.master
	return func() tea.Msg { _ = app.PruneVault(master); return nil }
}

func (m *model) showTenant(t string) error {
	if !app.TenantExists(t) {
		m.tenants = app.Tenants()
		err := fmt.Errorf("tenant %s is unavailable", t)
		m.setErr(err)
		return err
	}
	err := m.enterTenant(t)
	if m.active != 0 {
		m.switchTab(0)
	}
	return err
}

func (m *model) tenantMenu() overlay {
	u := &menu{ttl: "tenants"}
	for _, t := range m.tenants {
		t := t
		label := "  " + t
		if t == m.tenant {
			label = "● " + t
			u.cur = len(u.items)
		}
		switch n := len(tabsOf(m.tabs, t)); n {
		case 0:
		case 1:
			label += " (1 tab)"
		default:
			label += fmt.Sprintf(" (%d tabs)", n)
		}
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
			if m.showTenant(t) == nil {
				m.setStatus("tenant "+t, false)
			}
			return nil
		}})
	}
	u.items = append(u.items, menuItem{"+ new tenant…", (*model).newTenant})

	cur := m.tenant
	m.appendVaultItems(u)
	u.items = append(u.items, menuItem{"connection defaults & presets…", func(m *model) tea.Cmd {
		return m.connectionMenu()
	}})
	u.items = append(u.items, menuItem{"delete tenant " + cur + "…", func(m *model) tea.Cmd {
		return m.confirmTenantDelete(cur)
	}})
	return u
}

func (m *model) newTenant() tea.Cmd {
	p := newPrompt("new tenant", "name [a-z0-9-]", false)
	p.submit = func(m *model, v string) tea.Cmd {
		v = strings.TrimSpace(v)
		if err := app.CreateTenant(v); err != nil {
			p.err = err.Error()
			return nil
		}
		m.close(p)
		m.tenantResult("created", v, m.showTenant(v))
		return nil
	}
	m.ov = p
	return textinput.Blink
}

func (m *model) confirmTenantDelete(cur string) tea.Cmd {
	if n := m.tabsUsing(cur); n > 0 {
		what := fmt.Sprintf("%d open tabs: close them first", n)
		if n == 1 {
			what = "an open tab: close it first"
		}
		m.setStatus("tenant "+cur+" has "+what, true)
		return nil
	}
	remove, err := app.PrepareTenantRemoval(cur)
	if err != nil {
		m.setErr(err)
		return nil
	}
	m.ov = &confirm{ttl: "delete tenant",
		text: []string{fmt.Sprintf("Delete tenant %s with all its hosts, passwords and history? [y/N]", cur)},
		yes: func(m *model) tea.Cmd {
			warning := remove()
			if warning != nil && !app.IsWarning(warning) {
				m.reload("")
				m.setErr(warning)
				return nil
			}
			m.afterTenantDelete(cur)
			if warning != nil {
				m.setStatus(m.status+", "+warning.Error(), m.isErr)
			}
			return m.prune()
		}}
	return nil
}

func (m *model) afterTenantDelete(cur string) {
	next := config.DefaultTenant
	if ts := app.Tenants(); len(ts) > 0 && cur == config.DefaultTenant {
		next = ts[0]
	}
	if !app.TenantExists(next) {
		if err := app.CreateTenant(next); err != nil {
			m.selectTenant(next)
			m.setHostList("", hostRename{}, nil)
			m.setStatus("deleted tenant "+cur+", cannot create "+next+": "+err.Error(), true)
			return
		}
	}
	m.tenantResult("deleted", cur, m.enterTenant(next))
}

func (m *model) appendVaultItems(u *menu) {
	if app.VaultExists() {
		u.items = append(u.items, menuItem{"change master password…", func(m *model) tea.Cmd {
			var old string
			return m.askMaster("change master password", func(pw string) error {
				old = pw
				return app.CheckMaster(pw)
			}, func(m *model, err error) tea.Cmd {
				if err != nil {
					m.setStatus(err.Error(), true)
					return nil
				}
				return m.newMaster("change master password", func(n string) error {
					return app.ChangeMaster(old, n)
				}, func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("master password not changed: "+err.Error(), true)
					} else {
						m.setStatus("master password changed", false)
					}
					return nil
				})
			})
		}})
		if m.master != "" {
			u.items = append(u.items, menuItem{"lock vault (forget the master password)", func(m *model) tea.Cmd {
				m.master = ""
				vault.Forget()
				m.setStatus("vault locked", false)
				return nil
			}})
		}
	} else {
		u.items = append(u.items, menuItem{"create vault…", func(m *model) tea.Cmd {
			return m.newMaster("create vault", app.CreateVault,
				func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("vault not created: "+err.Error(), true)
					} else {
						m.setStatus("vault created", false)
					}
					return nil
				})
		}})
	}
}

func (m *model) toolsMenu() overlay {
	t, displayed := m.tenant, m.listCfg
	return &menu{ttl: "tools", items: []menuItem{
		{"import hosts from ~/.ssh/config into " + t, func(m *model) tea.Cmd {
			return m.importHosts(t, displayed)
		}},
		includeItem(t),
		{"doctor", (*model).showDoctor},
	}}
}

func (m *model) importHosts(t string, displayed *config.HostsFile) tea.Cmd {
	res, err := app.ImportSSHConfig(t, "", displayed)
	if err != nil && !app.IsWarning(err) {
		m.setErr(err)
		return nil
	}
	m.reload("")
	lines := []string{fmt.Sprintf("added %d, skipped %d", len(res.Added), len(res.Skipped))}
	if len(res.Added) > 0 {
		lines = append(lines, "added: "+strings.Join(res.Added, ", "))
	}
	for _, sk := range res.Skipped {
		lines = append(lines, "skipped: "+sk.Name+" ("+sk.Reason+")")
	}
	for _, w := range res.Warnings {
		lines = append(lines, "warning: "+w)
	}
	if err != nil {
		lines = append(lines, err.Error())
	}
	m.ov = &text{ttl: "import", lines: lines}
	return nil
}

func includeItem(t string) menuItem {
	if app.HasInclude() {
		return menuItem{"remove Include from ~/.ssh/config", func(m *model) tea.Cmd {
			m.ov = &confirm{ttl: "Include", text: []string{
				"Remove the line", "  " + app.IncludeLine(),
				"from ~/.ssh/config? `ssh lab.web1` stops working. [y/N]",
			}, yes: (*model).removeInclude}
			return nil
		}}
	}
	return menuItem{"add Include to ~/.ssh/config", func(m *model) tea.Cmd {
		m.ov = &confirm{ttl: "Include", text: []string{
			"Add at the top of ~/.ssh/config (a backup is made):", "  " + app.IncludeLine(),
			"Then plain ssh, scp and rsync know sx hosts (ssh " + t + ".web1). [y/N]",
		}, yes: (*model).addInclude}
		return nil
	}}
}

func (m *model) removeInclude() tea.Cmd {
	if err := app.RemoveInclude(); err != nil {
		m.setErr(err)
	} else {
		m.setStatus("Include removed from ~/.ssh/config", false)
	}
	return nil
}

func (m *model) addInclude() tea.Cmd {
	backup, err := app.AddInclude()
	switch {
	case err != nil:
		m.setErr(err)
	case backup != "":
		m.setStatus("Include added; backup "+backup, false)
	default:
		m.setStatus("~/.ssh/config includes sx hosts", false)
	}
	return nil
}

func (m *model) showDoctor() tea.Cmd {
	var lines []string
	for _, c := range app.Doctor() {
		mark := stOK.Render("ok  ")
		if !c.OK {
			mark = stErr.Render("warn")
		}
		lines = append(lines, fmt.Sprintf("%s %-12s %s", mark, c.Name, c.Detail))
	}
	m.ov = &text{ttl: "doctor", lines: lines}
	return nil
}

func (m *model) reloadForReview(name string) {
	m.reload(name)
	if selected := m.selected(); selected != nil && selected.Name == name {
		return
	}
	if slices.ContainsFunc(m.all, func(h app.HostView) bool { return h.Name == name }) {
		m.clearFilter(name)
	}
}
