package tui

import (
	"crypto/rand"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

func TestPasswordConflictBeforeSave(t *testing.T) {
	for _, action := range []string{"edit", "rename"} {
		t.Run(action, func(t *testing.T) {
			setup(t, "lab")
			for _, h := range []config.Host{{Name: "alpha", Host: "192.0.2.1"}, {Name: "beta", Host: "192.0.2.10"}} {
				if err := app.AddHost("lab", h); err != nil {
					t.Fatal(err)
				}
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			filterPasswordRows(t, m)
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			f := m.ov.(*hostForm)
			if action == "rename" {
				f.in[fName].SetValue("delta")
			}
			f.in[fPassword].SetValue(rand.Text())
			cfg := hostsOf(t, "lab")
			cfg.Find("alpha").Host = "192.0.2.2"
			if err := config.SaveHosts("lab", cfg); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if m.ov != f || !strings.Contains(f.err, "changed") || app.VaultExists() {
				t.Fatal("expected a conflict before saving the host")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			m.Update(tea.KeyPressMsg{Text: "y"})
			if m.ov != nil || hostsOf(t, "lab").Find("delta") != nil {
				t.Fatal("failed to discard the stale form")
			}
			retryFirstPassword(t, m, "alpha")
		})
	}
}

func TestPasswordConflictWhileLocked(t *testing.T) {
	setup(t, "lab")
	master, original := rand.Text(), rand.Text()
	if err := app.AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPassword("lab", master, "alpha", original); err != nil {
		t.Fatal(err)
	}
	vault.Forget()
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	f.in[fNote].SetValue("updated")
	f.in[fPassword].SetValue(rand.Text())
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if err := app.SavePreset("lab", "", &config.Preset{Port: 2222}); err != nil {
		t.Fatal(err)
	}
	m.Update(m.ov.(*prompt).submit(m, rand.Text())())
	if !m.isErr || !strings.Contains(m.status, "changed") || m.master != "" {
		t.Error("address conflict must leave the vault locked")
	}
	if hostsOf(t, "lab").Find("alpha").Note != "updated" {
		t.Fatal("lost the saved edit")
	}
	vault.Forget()
	d, err := vault.Open(master)
	if err != nil || d.Tenants["lab"]["alpha"] != original || d.Bindings["lab/alpha"] != "192.0.2.1" {
		t.Fatal("unexpected vault update")
	}
}

func TestPasswordConflictTenantSwitch(t *testing.T) {
	setup(t, "lab", "global")
	for _, tenant := range []string{"lab", "global"} {
		if err := app.AddHost(tenant, config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.AddHost("global", config.Host{Name: "beta", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	master := rand.Text()
	if err := app.SetPassword("lab", master, "alpha", rand.Text()); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.master = master
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if err := m.showTenant("global"); err != nil {
		t.Fatal(err)
	}
	m.filter.SetValue("beta")
	m.apply()
	m.Update(cmd())
	if m.ov != nil || m.filter.Value() != "beta" || m.selected().Name != "beta" {
		t.Fatal("password lookup from the previous tenant interrupted the selection")
	}
}
