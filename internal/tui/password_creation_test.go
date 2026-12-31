package tui

import (
	"crypto/rand"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

func TestFirstPasswordAfterHostSave(t *testing.T) {
	for _, mode := range []string{"cancel", "same master", "different master", "changed port"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab", "global")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(app.AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}))
			must(app.AddHost("global", config.Host{Name: "beta", Host: "192.0.2.2"}))
			master, first, second := rand.Text(), rand.Text(), rand.Text()
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			f := m.ov.(*hostForm)
			f.in[fName].SetValue("delta")
			f.in[fPassword].SetValue(first)
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			p := m.ov.(*prompt)
			if mode == "cancel" {
				p.update(m, tea.KeyPressMsg{Code: tea.KeyEsc})
				cfg := hostsOf(t, "lab")
				if cfg.Find("alpha") != nil || cfg.Find("delta") == nil || app.VaultExists() {
					t.Fatal("cancellation did not preserve the saved host alone")
				}
				return
			}
			p.submit(m, master)
			other := master
			if mode == "different master" {
				other = rand.Text()
			}
			must(app.SetPassword("global", other, "beta", second))
			if mode == "changed port" {
				must(app.SavePreset("lab", "", &config.Preset{Port: 2222}))
			}
			m.Update(m.ov.(*prompt).submit(m, master)())
			vault.Forget()
			d, err := vault.Open(other)
			must(err)
			if d.Tenants["global"]["beta"] != second || d.Bindings["global/beta"] != "192.0.2.2" {
				t.Fatal("lost the independently created entry")
			}
			if mode == "same master" {
				if m.isErr || d.Tenants["lab"]["delta"] != first || d.Bindings["lab/delta"] != "192.0.2.1" {
					t.Fatal("independent vault creation blocked the save")
				}
			} else if _, ok := d.Get("lab", "delta"); ok || !m.isErr {
				t.Fatal("expected the second save to fail without storing a password")
			}
		})
	}
}
