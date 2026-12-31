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

func TestFirstPasswordDuringRename(t *testing.T) {
	for _, change := range []string{"address", "inherited port", "inherited login before save", "note"} {
		t.Run(change, func(t *testing.T) {
			setup(t, "lab")
			if err := app.AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			if err := app.AddHost("lab", config.Host{Name: "beta", Host: "192.0.2.10"}); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			filterPasswordRows(t, m)
			master, pw := rand.Text(), rand.Text()
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			f := m.ov.(*hostForm)
			f.in[fName].SetValue("delta")
			f.in[fPassword].SetValue(pw)
			if change == "inherited login before save" {
				if err := app.SavePreset("lab", "", &config.Preset{User: "deploy"}); err != nil {
					t.Fatal(err)
				}
			}
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			m.ov.(*prompt).submit(m, master)
			current := hostsOf(t, "lab").Find("delta")
			if current == nil || app.VaultExists() {
				t.Fatal("expected the renamed host before vault creation")
			}
			next := *current
			var err error
			switch change {
			case "address":
				next.Host = "192.0.2.2"
				err = app.UpdateHost("lab", *current, next)
			case "inherited port":
				err = app.SavePreset("lab", "", &config.Preset{Port: 2222})
			case "note":
				next.Note = "updated"
				err = app.UpdateHost("lab", *current, next)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil {
				t.Fatal(err)
			}
			m.Update(m.ov.(*prompt).submit(m, master)())
			after, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil || !bytes.Equal(before, after) {
				t.Error("changed the concurrent edit")
			}
			vault.Forget()
			if change == "note" {
				saved, err := app.Passwords("lab", master, []string{"delta"})
				if err != nil || saved["delta"] != pw || m.isErr {
					t.Fatal("unrelated edit blocked password storage")
				}
			} else if app.VaultExists() || !m.isErr || !strings.Contains(m.status, "changed") {
				t.Fatal("expected an address conflict before writing the first password")
			} else {
				retryFirstPassword(t, m, "delta")
			}
		})
	}
}

func retryFirstPassword(t *testing.T, m *model, name string) {
	t.Helper()
	f := hostsOf(t, "lab")
	current := f.ResolveHost(*f.Find(name))
	want := app.Addr(&current)
	if row := m.selected(); row == nil || row.Name != name || app.Addr(&row.Host) != want {
		t.Error("list does not show the changed login")
	}
	master, pw := rand.Text(), rand.Text()
	m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	m.ov.(*prompt).submit(m, pw)
	m.ov.(*prompt).submit(m, master)
	m.Update(m.ov.(*prompt).submit(m, master)())
	vault.Forget()
	d, err := vault.Open(master)
	if err != nil || m.isErr || d.Tenants["lab"][name] != pw || d.Bindings["lab/"+name] != want || len(d.Tenants["lab"]) != 1 {
		t.Fatal("retry failed to bind the new password to the current login")
	}
}
