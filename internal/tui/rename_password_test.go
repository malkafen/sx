package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

func TestRenameDuringVaultUpdate(t *testing.T) {
	for _, action := range []string{"confirm", "cancel", "wrong master", "concurrent edit", "no entry", "key", "unset", "key without entry", "changed defaults"} {
		t.Run(action, func(t *testing.T) {
			setup(t, "lab", "global")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			const master = "synthetic master"
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "password"}
			must(app.AddHost("lab", h))
			must(app.AddHost("global", config.Host{Name: "beta", Host: "192.0.2.2"}))
			empty := action == "no entry" || action == "key without entry"
			if empty {
				must(app.CreateVault(master))
			} else {
				must(app.SetPassword("lab", master, "alpha", "first"))
			}
			if action == "key" || action == "unset" || action == "key without entry" {
				next := h
				next.Auth = "key"
				if action == "unset" {
					next.Auth = ""
				}
				must(app.UpdateHost("lab", h, next))
				h = next
			}
			vault.Forget()
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			m.ov.(*hostForm).in[fName].SetValue("delta")
			if action == "changed defaults" {
				m.ov.(*hostForm).in[fPassword].SetValue(master)
			}
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			p, ok := m.ov.(*prompt)
			if !ok {
				t.Fatal("rename did not check the shared vault")
			}
			if hostsOf(t, "lab").Find("alpha") == nil {
				t.Error("rename published before unlock")
			}
			must(app.SetPassword("global", master, "beta", "second"))
			renamed := false
			switch action {
			case "cancel":
				p.update(m, tea.KeyPressMsg{Code: tea.KeyEsc})
			case "wrong master":
				m.Update(p.submit(m, "incorrect master")())
			case "changed defaults":
				cfg := hostsOf(t, "lab")
				cfg.Defaults.Port = 2222
				must(config.SaveHosts("lab", cfg))
				m.Update(p.submit(m, master)())
			case "concurrent edit":
				newer := h
				newer.Host = "192.0.2.3"
				must(app.UpdateHost("lab", h, newer))
				m.Update(p.submit(m, master)())
			default:
				m.Update(p.submit(m, master)())
				renamed = true
			}
			name, other := "alpha", "delta"
			if renamed {
				name, other = other, name
			}
			f := hostsOf(t, "lab")
			if f.Find(name) == nil || f.Find(other) != nil {
				t.Errorf("expected only %s after %s", name, action)
			}
			vault.Forget()
			d, err := vault.Open(master)
			must(err)
			if d.Tenants["global"]["beta"] != "second" {
				t.Error("lost concurrent password")
			}
			if strings.Contains(m.status, "password moved") != (renamed && !empty) {
				t.Errorf("misleading status %q", m.status)
			}
			if saved := f.Find(name); saved == nil || saved.Auth != h.Auth {
				t.Error("unexpected authentication change")
			}
			if empty {
				return
			}
			if d.Tenants["lab"][name] != "first" || d.Bindings["lab/"+name] != "192.0.2.1" ||
				len(d.Tenants["lab"]) != 1 || d.Bindings["lab/"+other] != "" {
				t.Error("password or binding lost or duplicated")
			}
		})
	}
}
