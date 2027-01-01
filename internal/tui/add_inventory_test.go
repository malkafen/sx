package tui

import (
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestAddHostMissingInventory(t *testing.T) {
	for _, action := range []string{"add", "copy", "paste"} {
		for _, missing := range []string{"file", "tenant"} {
			t.Run(action+"/"+missing, func(t *testing.T) {
				setup(t, "lab")
				if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
					t.Fatal(err)
				}
				m := New(Options{Tenant: "lab"}).(*model)
				defer m.shutdown()
				save := prepareHostAddition(t, m, action)
				path := paths.HostsFile("lab")
				if missing == "tenant" {
					path = paths.TenantDir("lab")
				}
				if err := os.Rename(path, path+".offline"); err != nil {
					t.Fatal(err)
				}
				save()
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("recreated %s: %v", missing, err)
				}
				checkPendingAddition(t, m, action)
				if err := os.Rename(path+".offline", path); err != nil {
					t.Fatal(err)
				}
				save()
				cfg := hostsOf(t, "lab")
				if len(cfg.Hosts) != 2 || cfg.Find("web") == nil || m.ov != nil || m.isErr {
					t.Fatalf("retry failed: %q", m.status)
				}
			})
		}
	}
}

func checkPendingAddition(t *testing.T, m *model, action string) {
	t.Helper()
	if h := m.selected(); h == nil || h.Name != "web" {
		t.Fatal("lost selection")
	}
	if action == "paste" {
		if !m.isErr || m.yanked == nil {
			t.Fatal("missing warning or lost register")
		}
	} else if f, ok := m.ov.(*hostForm); !ok || f.err == "" || f.in[fNote].Value() != "pending" {
		t.Fatal("missing warning or lost edits")
	}
}

func prepareHostAddition(t *testing.T, m *model, action string) func() {
	t.Helper()
	if action == "paste" {
		m.Update(digitKey("yy"))
		return func() { m.Update(digitKey("p")) }
	}
	key := 'a'
	if action == "copy" {
		key = 'y'
	}
	m.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	if action == "add" {
		f.in[fName].SetValue("api")
		f.in[fAddress].SetValue("192.0.2.2")
	}
	f.in[fNote].SetValue("pending")
	return func() { m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}) }
}

func TestAddFirstHostWithoutInventory(t *testing.T) {
	setup(t, "lab")
	if err := os.Remove(paths.HostsFile("lab")); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	save := prepareHostAddition(t, m, "add")
	save()
	if m.ov != nil || hostsOf(t, "lab").Find("api") == nil {
		t.Fatal("failed to create first host")
	}
}
