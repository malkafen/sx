package tui

import (
	"errors"
	"fmt"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

func (m *model) offerPassword(s *app.Session) {
	r, t := s.Result, s.Tenant()
	host, typed := r.Host, r.Typed
	addr := passwordAddress(t, host)
	if expected := s.PreparedAddress(); expected != "" && expected != addr {
		return
	}
	m.offers = append(m.offers, &confirm{ttl: "password",
		text: []string{
			fmt.Sprintf("You typed the password for %s by hand.", host),
			"Store it in the vault? [y/N]",
		},
		yes: func(m *model) tea.Cmd {
			if addr == "" || passwordAddress(t, host) != addr {
				m.setStatus(host+" changed: password not stored", true)
				return nil
			}
			if typed != "" {
				return m.storePasswordAt(t, host, typed, addr)
			}
			return m.askPassword(t, host, addr)
		},
		no: func(m *model) tea.Cmd {
			m.setStatus("password not stored · ctrl+p stores it", false)
			return nil
		}})
}

func passwordAddress(tenant, name string) string {
	f, err := config.LoadHosts(tenant)
	if err == nil {
		if h := f.Find(name); h != nil {
			resolved := f.ResolveHost(*h)
			return app.Addr(&resolved)
		}
	}
	return ""
}

func (m *model) askPassword(t, host, addr string) tea.Cmd {
	p := newPrompt("password of "+host, "password for "+host, true)
	p.submit = func(m *model, v string) tea.Cmd {
		if v == "" {
			p.err = "empty password"
			return nil
		}
		m.close(p)
		return m.storePasswordAt(t, host, v, addr)
	}
	m.ov = p
	return textinput.Blink
}

func (m *model) showEditWarning(warning error) {
	if warning != nil {
		m.setStatus(warning.Error()+" · "+m.status, true)
	}
}

func (m *model) storePasswordAt(t, host, pw, addr string) tea.Cmd {
	return m.savePassword(t, host, pw, addr, nil)
}

func (m *model) savePassword(t, host, pw, addr string, warning error) tea.Cmd {
	return m.withMaster("store password of "+host,
		func(master string) error { return app.SetPasswordAt(t, master, host, pw, addr) },
		func(m *model, err error) tea.Cmd {
			if !m.passwordSaved(t, host, err) {
				m.showEditWarning(warning)
				return nil
			}
			m.setStatus("password of "+host+" stored in the vault", false)
			if err != nil {
				m.setErr(err)
			}
			m.showEditWarning(warning)
			return nil
		})
}

func (m *model) passwordSaved(tenant, host string, err error) bool {
	if err != nil && !app.IsWarning(err) {
		if tenant == m.tenant && !errors.Is(err, errCancelled) {
			m.reloadForReview(host)
		}
		m.passwordFailure(err)
		return false
	}
	if tenant == m.tenant {
		m.reload(host)
	}
	return true
}

func (m *model) passwordFailure(err error) {
	if errors.Is(err, app.ErrPasswordStored) {
		m.setErr(err)
		return
	}
	m.setStatus("password not stored: "+err.Error(), true)
}

// passwordMenu: set or delete the stored password of a host (ctrl+p).
func (m *model) passwordMenu(h *app.HostView) tea.Cmd {
	t, host, addr := m.tenant, h.Name, app.Addr(&h.Host)
	if !app.VaultExists() {
		return m.askPassword(t, host, addr)
	}
	pending := newPrompt("password of "+host, "master password", true)
	pending.busy = true
	m.ov = pending
	var master string
	var has bool
	return m.askMaster("password of "+host, func(pw string) error {
		var err error
		has, err = app.HasPassword(t, pw, host)
		master = pw
		return err
	}, func(m *model, err error) tea.Cmd {
		m.close(pending)
		if t != m.tenant || m.ov != nil {
			return nil
		}
		if err != nil {
			m.setStatus("password of "+host+": "+err.Error(), true)
			return nil
		}
		items := []menuItem{{"set password", func(m *model) tea.Cmd {
			return m.replacePassword(t, host, addr, master)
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

func (m *model) replacePassword(t, host, addr, master string) tea.Cmd {
	p := newPrompt("password of "+host, "password for "+host, true)
	p.submit = func(m *model, v string) tea.Cmd {
		if v == "" {
			p.err = "empty password"
			return nil
		}
		p.busy = true
		return background(func() error {
			return app.SetPasswordAt(t, master, host, v, addr)
		}, func(m *model, err error) tea.Cmd {
			m.close(p)
			if m.passwordSaved(t, host, err) {
				m.setStatus("password of "+host+" stored", false)
			}
			return nil
		})
	}
	m.ov = p
	return textinput.Blink
}

// background runs op off the UI goroutine and passes its error to done.
func background(op func() error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		err := op()
		return applyMsg(func(m *model) tea.Cmd { return done(m, err) })
	}
}

// errCancelled is what askMaster reports when its prompt is closed.
var errCancelled = errors.New("cancelled")

// askMaster runs op with the master password in the background: the
// remembered one, or one typed by the user (3 attempts).
// done gets op's final error.
func (m *model) askMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	if m.master != "" {
		master := m.master
		return background(func() error { return op(master) }, func(m *model, err error) tea.Cmd {
			if errors.Is(err, vault.ErrBadPassword) || errors.Is(err, vault.ErrNoVault) {
				m.master = ""
				vault.Forget()
				if app.VaultExists() {
					return m.askMaster(title, op, done)
				}
			}
			return done(m, err)
		})
	}
	attempts := 0
	var open func(m *model, errText string) tea.Cmd
	open = func(m *model, errText string) tea.Cmd {
		p := newPrompt(title, "master password", true)
		p.err = errText
		p.cancel = func(m *model) tea.Cmd { return done(m, errCancelled) }
		p.submit = func(m *model, v string) tea.Cmd {
			if v == "" {
				p.err = "empty password"
				return nil
			}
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
					} else {
						m.rememberMaster(v, err)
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

func (m *model) rememberMaster(master string, err error) {
	if err == nil || app.IsWarning(err) || errors.Is(err, app.ErrPasswordStored) {
		m.master = master
	} else if m.master == "" {
		vault.Forget()
	}
}

// newMaster asks for a new master password twice and runs op with it.
func (m *model) newMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	p1 := newPrompt(title, fmt.Sprintf("new master password for all tenants (min %d chars)", vault.MinMasterLen), true)
	p1.cancel = func(m *model) tea.Cmd { return done(m, errCancelled) }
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
				m.rememberMaster(first, err)
				return done(m, err)
			})
		}
		m.ov = p2
		return textinput.Blink
	}
	m.ov = p1
	return textinput.Blink
}

// withMaster uses the existing vault or creates it.
func (m *model) withMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	if app.VaultExists() {
		return m.askMaster(title, op, done)
	}
	m.master = ""
	vault.Forget()
	return m.newMaster(title+" · new vault", op, done)
}
