// Package tui is the sx user interface: host list with fuzzy filter, forms,
// tenant and vault management. Connections run ssh with the terminal handed
// over and return to the list.
package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

var (
	stTitle = lipgloss.NewStyle().Bold(true)
	stSel   = lipgloss.NewStyle().Bold(true).Reverse(true)
	stDim   = lipgloss.NewStyle().Faint(true)
	stErr   = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	stOK    = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
)

// Options are the start parameters from the command line.
type Options struct {
	Tenant string   // existing or to be created after confirmation
	Filter string   // initial filter text
	Target string   // connect right away (saved host or address)
	Args   []string // ssh options and command for Target
	Name   string   // name for a new address
}

// New returns the TUI model (exported for tests).
func New(o Options) tea.Model {
	m := &model{tenant: o.Tenant, start: o, w: 80, h: 24}
	m.filter = textinput.New()
	m.filter.Prompt = "> "
	m.filter.Placeholder = "filter, or user@host[:port] [-p port] [-i key] [-J jump] + enter"
	m.filter.SetValue(o.Filter)
	m.filter.Focus()
	_ = m.filter.Cursor.SetMode(cursor.CursorStatic)
	if app.TenantExists(o.Tenant) {
		m.enterTenant(o.Tenant)
	} else {
		m.ov = &confirm{
			ttl:  "new tenant",
			text: []string{fmt.Sprintf("Tenant %q does not exist. Create it? [y/N]", o.Tenant)},
			yes: func(m *model) tea.Cmd {
				if err := app.CreateTenant(m.tenant); err != nil {
					m.setStatus(err.Error(), true)
					return tea.Quit
				}
				m.enterTenant(m.tenant)
				m.setStatus("created tenant "+m.tenant, false)
				return m.startTarget()
			},
			no: func(m *model) tea.Cmd { return tea.Quit },
		}
	}
	return m
}

// Run starts the TUI.
func Run(o Options) error {
	_, err := tea.NewProgram(New(o), tea.WithAltScreen()).Run()
	return err
}

type model struct {
	tenant  string
	tenants []string
	all     []app.HostView
	shown   []app.HostView
	cur     int
	top     int
	filter  textinput.Model
	status  string
	isErr   bool
	w, h    int
	ov      overlay
	start   Options
}

type startMsg struct{}

type connDoneMsg struct {
	s   *app.Session
	err error
}

func (m *model) Init() tea.Cmd {
	if m.ov == nil && m.start.Target != "" {
		return func() tea.Msg { return startMsg{} }
	}
	return textinput.Blink
}

func (m *model) startTarget() tea.Cmd {
	if m.start.Target == "" {
		return nil
	}
	o := m.start
	m.start.Target = ""
	return m.connect(app.Request{Tenant: m.tenant, Target: o.Target, Args: o.Args, Name: o.Name})
}

func (m *model) setStatus(s string, isErr bool) { m.status, m.isErr = s, isErr }

func (m *model) setErr(err error) { m.setStatus(err.Error(), !app.IsWarning(err)) }

// close removes overlay o if it is the open one.
func (m *model) close(o overlay) {
	if m.ov == o {
		m.ov = nil
	}
}

// enterTenant makes t the active tenant and remembers it for the next start.
func (m *model) enterTenant(t string) {
	m.tenant = t
	m.tenants = app.Tenants()
	_ = app.UseTenant(t)
	m.cur, m.top = 0, 0
	m.reload("")
}

// reload reads the hosts again and selects name if given.
func (m *model) reload(name string) {
	m.tenants = app.Tenants()
	hs, err := app.Hosts(m.tenant)
	if err != nil {
		m.setStatus(err.Error(), true)
	}
	m.all = hs
	m.apply()
	if name != "" {
		for i, h := range m.shown {
			if h.Name == name {
				m.cur = i
			}
		}
	}
}

func (m *model) apply() {
	q := strings.TrimSpace(m.filter.Value())
	if q == "" {
		m.shown = m.all
	} else {
		src := make([]string, len(m.all))
		for i, h := range m.all {
			src[i] = h.Name + " " + app.Addr(&h.Host) + " " + strings.Join(h.Groups, " ") + " " + h.Note
		}
		ms := fuzzy.Find(q, src)
		sort.SliceStable(ms, func(i, j int) bool { return ms[i].Score > ms[j].Score })
		m.shown = nil
		for _, x := range ms {
			m.shown = append(m.shown, m.all[x.Index])
		}
	}
	m.cur = max(0, min(m.cur, len(m.shown)-1))
}

func (m *model) selected() *app.HostView {
	if m.cur < len(m.shown) {
		return &m.shown[m.cur]
	}
	return nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case applyMsg:
		return m, msg(m)
	case startMsg:
		return m, m.startTarget()
	case connDoneMsg:
		return m, m.connDone(msg)
	}
	if m.ov != nil {
		return m, m.ov.update(m, msg)
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		return m, cmd
	}
	return m, m.key(k)
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	h := m.selected()
	switch k.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		if m.filter.Value() != "" {
			m.filter.SetValue("")
			m.apply()
			return nil
		}
		return tea.Quit
	case "up", "ctrl+k":
		m.cur = max(0, m.cur-1)
		return nil
	case "down", "ctrl+j":
		m.cur = min(max(0, len(m.shown)-1), m.cur+1)
		return nil
	case "pgup":
		m.cur = max(0, m.cur-m.listHeight())
		return nil
	case "pgdown":
		m.cur = max(0, min(len(m.shown)-1, m.cur+m.listHeight()))
		return nil
	case "tab", "shift+tab":
		d := 1
		if k.String() == "shift+tab" {
			d = -1
		}
		if t := app.NextTenant(m.tenant, d); t != m.tenant {
			m.enterTenant(t)
			m.setStatus("tenant "+t, false)
		}
		return nil
	case "enter":
		return m.enter()
	case "ctrl+a":
		m.ov = newHostForm("new host · "+m.tenant, m.tenant, "", m.formSeed())
		return textinput.Blink
	case "ctrl+e":
		if h == nil {
			return nil
		}
		m.ov = newHostForm("edit "+h.Name, m.tenant, h.Name, h.Host)
		return textinput.Blink
	case "ctrl+y":
		if h == nil {
			return nil
		}
		c := h.Host
		c.Name = app.CopyName(m.tenant, h.Name)
		m.ov = newHostForm("copy of "+h.Name, m.tenant, "", c)
		return textinput.Blink
	case "ctrl+d":
		if h == nil {
			return nil
		}
		name := h.Name
		m.ov = &confirm{ttl: "delete", text: []string{fmt.Sprintf("Delete host %s (%s)? [y/N]", name, app.Addr(&h.Host))},
			yes: func(m *model) tea.Cmd {
				if err := app.RemoveHost(m.tenant, name); err != nil {
					m.setErr(err)
				} else {
					m.setStatus("deleted "+name, false)
				}
				m.reload("")
				return nil
			}}
		return nil
	case "ctrl+p":
		if h == nil {
			return nil
		}
		return m.passwordMenu(h.Name)
	case "ctrl+t":
		m.ov = m.tenantMenu()
		return nil
	case "ctrl+x":
		m.ov = m.toolsMenu()
		return nil
	case "?":
		if m.filter.Value() == "" {
			m.ov = &text{ttl: "keys", lines: textLines(helpText)}
			return nil
		}
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(k)
	m.apply()
	return cmd
}

// formSeed prefills the add form from an address typed into the filter.
func (m *model) formSeed() config.Host {
	q := strings.Fields(m.filter.Value())
	if len(q) == 0 || len(m.shown) > 0 {
		return config.Host{}
	}
	u, h, p, err := config.ParseAddress(q[0])
	if err != nil {
		return config.Host{}
	}
	return config.Host{Host: h, User: u, Port: p}
}

// enter connects to the selected host or to the address in the filter.
func (m *model) enter() tea.Cmd {
	q := strings.TrimSpace(m.filter.Value())
	fields := strings.Fields(q)
	h := m.selected()
	exact := false
	for _, x := range m.all {
		if x.Name == q {
			exact = true
		}
	}
	if q != "" && !exact && (h == nil || strings.ContainsAny(q, "@ ")) {
		return m.connect(app.Request{Tenant: m.tenant, Target: fields[0], Args: fields[1:]})
	}
	if exact {
		return m.connect(app.Request{Tenant: m.tenant, Target: q})
	}
	if h == nil {
		return nil
	}
	return m.connect(app.Request{Tenant: m.tenant, Target: h.Name})
}

// connect prepares a session, asks for the master password if stored
// passwords may be needed, and hands the terminal to ssh.
func (m *model) connect(r app.Request) tea.Cmd {
	s, err := app.Prepare(r)
	if err != nil {
		m.setErr(err)
		return nil
	}
	if !s.NeedsVault() {
		return m.exec(s)
	}
	t := r.Tenant
	return m.askMaster(t, "connect "+s.Label(), func(master string) error {
		pw, err := app.Passwords(t, master, s.PasswordHosts())
		if err != nil {
			return err
		}
		return s.UsePasswords(pw)
	}, func(m *model, err error) tea.Cmd {
		if err != nil {
			m.setStatus("not connected: "+err.Error(), true)
			return nil
		}
		return m.exec(s)
	})
}

func (m *model) exec(s *app.Session) tea.Cmd {
	m.setStatus("ssh "+s.Label()+"…", false)
	return tea.Exec(s, func(err error) tea.Msg { return connDoneMsg{s, err} })
}

func (m *model) connDone(msg connDoneMsg) tea.Cmd {
	r := msg.s.Result
	t := msg.s.Tenant()
	if t != m.tenant {
		m.enterTenant(t)
	}
	if r.Host != "" {
		m.filter.SetValue("")
	}
	m.reload(r.Host)
	label := msg.s.Label()
	switch {
	case msg.err != nil:
		m.setStatus("ssh: "+msg.err.Error(), true)
	case r.Err != nil && !app.IsWarning(r.Err):
		m.setStatus(r.Err.Error(), true)
	case !r.Authed:
		line := r.LastLine
		if line == "" {
			line = fmt.Sprintf("exit %d", r.Code)
		}
		if r.Host == "" {
			line += " (not saved)"
		}
		m.setStatus(label+": "+line, true)
	case r.Saved:
		m.setStatus(fmt.Sprintf("saved %s as %s (ctrl+e to edit)", label, r.Host), false)
	case r.Code != 0:
		m.setStatus(fmt.Sprintf("%s: exit %d", label, r.Code), r.Code == 255)
	default:
		m.setStatus("back from "+label, false)
	}
	if r.Err != nil && app.IsWarning(r.Err) {
		m.setStatus(m.status+"; "+r.Err.Error(), true)
	}
	if r.ManualPassword && r.Host != "" {
		host := r.Host
		m.ov = &confirm{ttl: "password",
			text: []string{
				fmt.Sprintf("You typed the password for %s by hand.", host),
				fmt.Sprintf("Store it in the vault of tenant %s? [y/N]", t),
			},
			yes: func(m *model) tea.Cmd { return m.askPassword(t, host) },
			no: func(m *model) tea.Cmd {
				m.setStatus("password not stored (ctrl+p to store it later)", false)
				return nil
			}}
	}
	return nil
}

// askPassword asks for a host password and stores it.
func (m *model) askPassword(t, host string) tea.Cmd {
	p := newPrompt("password of "+host, "password for "+host, true)
	p.submit = func(m *model, v string) tea.Cmd {
		if v == "" {
			p.err = "empty password"
			return nil
		}
		m.close(p)
		return m.storePassword(t, host, v)
	}
	m.ov = p
	return textinput.Blink
}

// storePassword saves a host password, creating the vault if needed.
func (m *model) storePassword(t, host, pw string) tea.Cmd {
	return m.withMaster(t, "store password of "+host,
		func(master string) error { return app.SetPassword(t, master, host, pw) },
		func(m *model, err error) tea.Cmd {
			if err != nil && !app.IsWarning(err) {
				m.setStatus("password not stored: "+err.Error(), true)
				return nil
			}
			m.reload(host)
			m.setStatus("password of "+host+" stored in the vault", false)
			if err != nil {
				m.setErr(err)
			}
			return nil
		})
}

// passwordMenu: set or delete the stored password of a host (ctrl+p).
func (m *model) passwordMenu(host string) tea.Cmd {
	t := m.tenant
	if !app.VaultExists(t) {
		return m.askPassword(t, host)
	}
	var master string
	var has bool
	return m.askMaster(t, "password of "+host, func(pw string) error {
		var err error
		has, err = app.HasPassword(t, pw, host)
		master = pw
		return err
	}, func(m *model, err error) tea.Cmd {
		if err != nil {
			m.setStatus("password of "+host+": "+err.Error(), true)
			return nil
		}
		items := []menuItem{{"set password", func(m *model) tea.Cmd {
			p := newPrompt("password of "+host, "password for "+host, true)
			p.submit = func(m *model, v string) tea.Cmd {
				if v == "" {
					p.err = "empty password"
					return nil
				}
				p.busy = true
				return func() tea.Msg {
					err := app.SetPassword(t, master, host, v)
					return applyMsg(func(m *model) tea.Cmd {
						m.close(p)
						m.reload(host)
						if err != nil && !app.IsWarning(err) {
							m.setStatus("password not stored: "+err.Error(), true)
						} else {
							m.setStatus("password of "+host+" stored", false)
						}
						return nil
					})
				}
			}
			m.ov = p
			return textinput.Blink
		}}}
		if has {
			items = append(items, menuItem{"delete stored password", func(m *model) tea.Cmd {
				return background(func() error { return app.DeletePassword(t, master, host) },
					func(m *model, err error) tea.Cmd {
						if err != nil {
							m.setStatus(err.Error(), true)
						} else {
							m.setStatus("password of "+host+" deleted", false)
						}
						return nil
					})
			}})
		}
		items = append(items, menuItem{"cancel", func(m *model) tea.Cmd { return nil }})
		m.ov = &menu{ttl: "password of " + host, items: items}
		return nil
	})
}

// background runs op off the UI goroutine and passes its error to done.
func background(op func() error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		err := op()
		return applyMsg(func(m *model) tea.Cmd { return done(m, err) })
	}
}

// askMaster asks for the master password of an existing vault (3 attempts)
// and runs op with it in the background. done gets op's final error.
func (m *model) askMaster(t, title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	attempts := 0
	var open func(m *model, errText string) tea.Cmd
	open = func(m *model, errText string) tea.Cmd {
		p := newPrompt(title, "master password ("+t+")", true)
		p.err = errText
		p.cancel = func(m *model) tea.Cmd { return done(m, errors.New("cancelled")) }
		p.submit = func(m *model, v string) tea.Cmd {
			p.busy = true
			return func() tea.Msg {
				err := op(v)
				return applyMsg(func(m *model) tea.Cmd {
					m.close(p)
					if errors.Is(err, vault.ErrBadPassword) {
						attempts++
						if attempts < app.MaxMasterAttempts {
							return open(m, fmt.Sprintf("wrong master password, attempts left: %d", app.MaxMasterAttempts-attempts))
						}
					}
					return done(m, err)
				})
			}
		}
		m.ov = p
		return textinput.Blink
	}
	return open(m, "")
}

// newMaster asks for a new master password twice and runs op with it.
func (m *model) newMaster(t, title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	p1 := newPrompt(title, fmt.Sprintf("new master password for %s (min %d chars)", t, vault.MinMasterLen), true)
	p1.cancel = func(m *model) tea.Cmd { return done(m, errors.New("cancelled")) }
	p1.submit = func(m *model, first string) tea.Cmd {
		if err := vault.ValidateMaster(first); err != nil {
			p1.err = err.Error()
			return nil
		}
		p2 := newPrompt(title, "repeat master password", true)
		p2.cancel = p1.cancel
		p2.submit = func(m *model, second string) tea.Cmd {
			if second != first {
				m.close(p2)
				p1.err = "passwords do not match"
				m.ov = p1
				return nil
			}
			p2.busy = true
			return background(func() error { return op(first) }, func(m *model, err error) tea.Cmd {
				m.close(p2)
				return done(m, err)
			})
		}
		m.ov = p2
		return textinput.Blink
	}
	m.ov = p1
	return textinput.Blink
}

// withMaster uses the existing vault or creates one.
func (m *model) withMaster(t, title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	if app.VaultExists(t) {
		return m.askMaster(t, title, op, done)
	}
	return m.newMaster(t, title+" · new vault", op, done)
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
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
			m.enterTenant(t)
			m.setStatus("tenant "+t, false)
			return nil
		}})
	}
	u.items = append(u.items, menuItem{"+ new tenant…", func(m *model) tea.Cmd {
		p := newPrompt("new tenant", "name [a-z0-9-]", false)
		p.submit = func(m *model, v string) tea.Cmd {
			v = strings.TrimSpace(v)
			if err := app.CreateTenant(v); err != nil {
				p.err = err.Error()
				return nil
			}
			m.close(p)
			m.enterTenant(v)
			m.setStatus("created tenant "+v, false)
			return nil
		}
		m.ov = p
		return textinput.Blink
	}})
	cur := m.tenant
	if app.VaultExists(cur) {
		u.items = append(u.items, menuItem{"change master password of " + cur + "…", func(m *model) tea.Cmd {
			var old string
			return m.askMaster(cur, "change master password", func(pw string) error {
				_, err := app.OpenVault(cur, pw)
				old = pw
				return err
			}, func(m *model, err error) tea.Cmd {
				if err != nil {
					m.setStatus(err.Error(), true)
					return nil
				}
				return m.newMaster(cur, "change master password", func(n string) error {
					return app.ChangeMaster(cur, old, n)
				}, func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("master password not changed: "+err.Error(), true)
					} else {
						m.setStatus("master password of "+cur+" changed", false)
					}
					return nil
				})
			})
		}})
	} else {
		u.items = append(u.items, menuItem{"create vault for " + cur + "…", func(m *model) tea.Cmd {
			return m.newMaster(cur, "create vault", func(n string) error { return app.CreateVault(cur, n) },
				func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("vault not created: "+err.Error(), true)
					} else {
						m.setStatus("vault of "+cur+" created", false)
					}
					return nil
				})
		}})
	}
	u.items = append(u.items, menuItem{"delete tenant " + cur + "…", func(m *model) tea.Cmd {
		m.ov = &confirm{ttl: "delete tenant",
			text: []string{fmt.Sprintf("Delete tenant %s with all its hosts, passwords and history? [y/N]", cur)},
			yes: func(m *model) tea.Cmd {
				if err := app.RemoveTenant(cur); err != nil && !app.IsWarning(err) {
					m.setErr(err)
					return nil
				}
				next := config.DefaultTenant
				if ts := app.Tenants(); len(ts) > 0 && cur == config.DefaultTenant {
					next = ts[0]
				}
				if !app.TenantExists(next) {
					if err := app.CreateTenant(next); err != nil {
						m.setErr(err)
					}
				}
				m.enterTenant(next)
				m.setStatus("deleted tenant "+cur, false)
				return nil
			}}
		return nil
	}})
	return u
}

func (m *model) toolsMenu() overlay {
	t := m.tenant
	u := &menu{ttl: "tools"}
	u.items = append(u.items, menuItem{"import hosts from ~/.ssh/config into " + t, func(m *model) tea.Cmd {
		res, err := app.ImportSSHConfig(t, "")
		if err != nil && !app.IsWarning(err) {
			m.setErr(err)
			return nil
		}
		m.reload("")
		lines := []string{fmt.Sprintf("added %d, skipped %d (name exists)", len(res.Added), len(res.Skipped))}
		if len(res.Added) > 0 {
			lines = append(lines, "added: "+strings.Join(res.Added, ", "))
		}
		if len(res.Skipped) > 0 {
			lines = append(lines, "skipped: "+strings.Join(res.Skipped, ", "))
		}
		for _, w := range res.Warnings {
			lines = append(lines, "warning: "+w)
		}
		if err != nil {
			lines = append(lines, err.Error())
		}
		m.ov = &text{ttl: "import", lines: lines}
		return nil
	}})
	if app.HasInclude() {
		u.items = append(u.items, menuItem{"remove Include from ~/.ssh/config", func(m *model) tea.Cmd {
			m.ov = &confirm{ttl: "Include", text: []string{"Remove the line", "  " + app.IncludeLine(), "from ~/.ssh/config? `ssh lab.web1` stops working. [y/N]"},
				yes: func(m *model) tea.Cmd {
					if err := app.RemoveInclude(); err != nil {
						m.setErr(err)
					} else {
						m.setStatus("Include removed from ~/.ssh/config", false)
					}
					return nil
				}}
			return nil
		}})
	} else {
		u.items = append(u.items, menuItem{"add Include to ~/.ssh/config", func(m *model) tea.Cmd {
			m.ov = &confirm{ttl: "Include", text: []string{
				"Add at the top of ~/.ssh/config (a backup is made):", "  " + app.IncludeLine(),
				"Then plain ssh, scp and rsync know sx hosts (ssh " + t + ".web1). [y/N]"},
				yes: func(m *model) tea.Cmd {
					backup, err := app.AddInclude()
					switch {
					case err != nil:
						m.setErr(err)
					case backup != "":
						m.setStatus("Include added; backup "+backup, false)
					default:
						m.setStatus("Include added to ~/.ssh/config", false)
					}
					return nil
				}}
			return nil
		}})
	}
	u.items = append(u.items, menuItem{"doctor", func(m *model) tea.Cmd {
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
	}})
	return u
}

const helpText = `type          fuzzy filter by name, address, groups, note
enter         connect to the selected host; with an address in the filter
              ([user@]host[:port] [-p port] [-i key] [-J jump]) connect and save it
↑↓ pgup pgdn  move
ctrl+a        add a host (saved without connecting)
ctrl+e        edit the selected host
ctrl+y        copy the selected host
ctrl+d        delete the selected host
ctrl+p        set / delete the stored password of the host
tab shift+tab next / previous tenant
ctrl+t        tenants: switch, create, delete, vault master password
ctrl+x        tools: import ~/.ssh/config, Include in ~/.ssh/config, doctor
?             this help
esc           clear the filter / close / quit

Any address you log in to is saved to the current tenant.`

// --- view ---

func (m *model) listHeight() int { return max(1, m.h-7) }

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	if n := lipgloss.Width(s); n < w {
		s += strings.Repeat(" ", w-n)
	}
	return s
}

// frame draws the box: title on the top border, hints on the bottom one.
func frame(w int, title, right string, body []string, hints string) string {
	inner := max(10, w-4)
	top := "┌ " + title + " "
	if right != "" {
		right = " " + right + " ┐"
	} else {
		right = "┐"
	}
	fill := w - lipgloss.Width(top) - lipgloss.Width(right)
	var b strings.Builder
	b.WriteString(top + strings.Repeat("─", max(0, fill)) + right + "\n")
	for _, l := range body {
		b.WriteString("│ " + pad(l, inner) + " │\n")
	}
	hints = ansi.Truncate(hints, w-4, "…")
	bottom := "└ " + hints + " "
	b.WriteString(bottom + strings.Repeat("─", max(0, w-lipgloss.Width(bottom)-1)) + "┘")
	return b.String()
}

func (m *model) View() string {
	w := max(40, m.w)
	inner := w - 4
	title := stTitle.Render("sx") + " · tenant: " + m.tenant
	n := m.listHeight()
	var body []string
	if m.ov != nil {
		ov := m.ov.view(inner, n+3)
		for len(ov) < n+3 {
			ov = append(ov, "")
		}
		body = append(body, ov[:n+3]...)
		body = append(body, m.statusLine())
		return frame(w, title+" · "+m.ov.title(), "", body, m.ov.hints())
	}
	m.filter.Width = inner - 3
	body = append(body, m.filter.View())
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+n {
		m.top = m.cur - n + 1
	}
	nameW, addrW := 8, 12
	for _, h := range m.shown {
		nameW = max(nameW, lipgloss.Width(h.Name))
		addrW = max(addrW, lipgloss.Width(app.Addr(&h.Host)))
	}
	nameW, addrW = min(nameW, inner/3), min(addrW, inner/3)
	for i := m.top; i < m.top+n; i++ {
		if i >= len(m.shown) {
			body = append(body, "")
			continue
		}
		h := m.shown[i]
		agoS := ago(h.LastUsed)
		rest := inner - 2 - nameW - addrW - 4 - 8
		row := pad(h.Name, nameW) + "  " + pad(app.Addr(&h.Host), addrW) + "  " + pad(strings.Join(h.Groups, ","), max(0, rest)) + " " + fmt.Sprintf("%8s", agoS)
		if i == m.cur {
			body = append(body, stSel.Render(pad("> "+row, inner)))
		} else {
			body = append(body, "  "+row)
		}
	}
	if len(m.all) == 0 {
		body[1] = stDim.Render("  no hosts yet: type user@host and press enter, or ctrl+a")
	} else if len(m.shown) == 0 {
		body[1] = stDim.Render("  no match: enter connects to \"" + strings.TrimSpace(m.filter.Value()) + "\" as an address")
	}
	body = append(body, stDim.Render(strings.Repeat("─", inner)))
	body = append(body, m.detail())
	body = append(body, m.statusLine())
	right := fmt.Sprintf("%d hosts", len(m.all))
	if len(m.shown) != len(m.all) {
		right = fmt.Sprintf("%d/%d hosts", len(m.shown), len(m.all))
	}
	return frame(w, title, right, body,
		"enter connect · ^a add · ^e edit · ^d del · ^p pass · ^t tenants · ^x tools · ? help · esc quit")
}

func (m *model) detail() string {
	h := m.selected()
	if h == nil {
		return ""
	}
	s := h.Name + "  " + h.Host.User
	if h.Host.User != "" {
		s += "@"
	}
	port := h.Port
	if port == 0 {
		port = 22
	}
	s += fmt.Sprintf("%s:%d", h.Host.Host, port)
	if h.Jump != "" {
		s += " via " + h.Jump
	}
	auth := h.Auth
	if auth == "" {
		auth = "key"
	}
	s += "  " + auth
	if h.Identity != "" {
		s += " " + h.Identity
	}
	if h.Note != "" {
		s += "  " + h.Note
	}
	return s
}

func (m *model) statusLine() string {
	if m.status == "" {
		return ""
	}
	if m.isErr {
		return stErr.Render(m.status)
	}
	return stOK.Render(m.status)
}
