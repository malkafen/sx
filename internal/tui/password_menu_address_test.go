package tui

import (
	"bytes"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestPasswordMenuAddressChange(t *testing.T) {
	for _, mode := range []string{
		"first address", "first port", "first stale login",
		"existing address", "existing port", "existing stale login", "existing note",
	} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			master, original, replacement := rand.Text(), rand.Text(), rand.Text()
			if err := app.AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			if err := app.AddHost("lab", config.Host{Name: "beta", Host: "192.0.2.10"}); err != nil {
				t.Fatal(err)
			}
			other := rand.Text()
			existing := strings.HasPrefix(mode, "existing")
			if existing {
				if err := app.SetPassword("lab", master, "alpha", original); err != nil {
					t.Fatal(err)
				}
				if err := app.SetPassword("lab", master, "beta", other); err != nil {
					t.Fatal(err)
				}
				vault.Forget()
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			filterPasswordRows(t, m)
			if strings.HasSuffix(mode, "stale login") {
				if err := app.SavePreset("lab", "", &config.Preset{User: "deploy"}); err != nil {
					t.Fatal(err)
				}
			}
			m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
			if existing {
				m.Update(m.ov.(*prompt).submit(m, master)())
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			cfg := hostsOf(t, "lab")
			switch {
			case strings.HasSuffix(mode, "port"):
				cfg.Defaults.Port = 2222
			case strings.HasSuffix(mode, "note"):
				cfg.Find("alpha").Note = "updated"
			case strings.HasSuffix(mode, "address"):
				cfg.Find("alpha").Host = "192.0.2.2"
			}
			if err := config.SaveHosts("lab", cfg); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil {
				t.Fatal(err)
			}
			cmd := m.ov.(*prompt).submit(m, replacement)
			if !existing {
				m.ov.(*prompt).submit(m, master)
				cmd = m.ov.(*prompt).submit(m, master)
			}
			m.Update(cmd())
			after, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil || !bytes.Equal(before, after) {
				t.Error("changed the concurrent edit")
			}
			vault.Forget()
			if mode == "existing note" {
				saved, err := app.Passwords("lab", master, []string{"alpha"})
				if err != nil || saved["alpha"] != replacement || m.isErr {
					t.Fatal("unrelated edit blocked replacement")
				}
				return
			}
			if !m.isErr || !strings.Contains(m.status, "changed") {
				t.Error("expected an address conflict")
			}
			if !strings.HasSuffix(mode, "address") && m.filter.Value() == "" {
				t.Error("cleared a filter that still matches")
			}
			if existing {
				d, err := vault.Open(master)
				if err != nil || d.Tenants["lab"]["alpha"] != original || d.Bindings["lab/alpha"] != "192.0.2.1" {
					t.Fatal("overwrote the original password or its binding")
				}
				retryExistingPassword(t, m, master, other)
			} else if app.VaultExists() {
				t.Fatal("created a vault after the host changed")
			} else {
				retryFirstPassword(t, m, "alpha")
			}
		})
	}
}

func filterPasswordRows(t *testing.T, m *model) {
	t.Helper()
	m.Update(tea.KeyPressMsg{Text: "/'192.0.2.1"})
	if len(m.shown) != 2 || m.selected().Name != "alpha" {
		t.Fatal("expected two matches starting at alpha")
	}
}

func retryExistingPassword(t *testing.T, m *model, master, other string) {
	t.Helper()
	vault.Forget()
	pw := rand.Text()
	f := hostsOf(t, "lab")
	current := f.ResolveHost(*f.Find("alpha"))
	if row := m.selected(); row == nil || row.Name != "alpha" || app.Addr(&row.Host) != app.Addr(&current) {
		t.Error("expected the updated alpha after the conflict")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	m.Update(cmd())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(m.ov.(*prompt).submit(m, pw)())
	vault.Forget()
	d, err := vault.Open(master)
	if err != nil || m.isErr || d.Tenants["lab"]["alpha"] != pw || d.Bindings["lab/alpha"] != app.Addr(&current) || d.Tenants["lab"]["beta"] != other {
		t.Fatal("retry did not update only the selected password")
	}
}
