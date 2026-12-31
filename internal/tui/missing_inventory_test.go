package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestSelectionMissingInventory(t *testing.T) {
	for _, mode := range []string{"file", "linked tenant", "changed on return", "typed preset"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{
				Presets: map[string]config.Preset{"vpn": {Port: 2222}},
				Hosts: []config.Host{
					{Name: "web1", Host: "192.0.2.1"},
					{Name: "web2", Host: "192.0.2.2"},
				},
			}
			save := func() {
				t.Helper()
				if err := config.SaveHosts("lab", f); err != nil {
					t.Fatal(err)
				}
			}
			save()
			path := paths.HostsFile("lab")
			if mode == "linked tenant" {
				path = filepath.Join(t.TempDir(), "inventory")
				if err := os.Rename(paths.TenantDir("lab"), path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, paths.TenantDir("lab")); err != nil {
					t.Fatal(err)
				}
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			enter := func() { m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) }
			typed := mode == "typed preset"
			if typed {
				m.Update(digitKey("/web1 @vpn"))
			} else {
				m.Update(digitKey("j /'web1"))
				enter()
				if len(m.shown) != 1 || !m.isMarked("web2") || m.selected() == nil || m.selected().Name != "web1" {
					t.Fatal("expected a hidden mark")
				}
			}
			filter := m.filter.Value()
			if err := os.Rename(path, path+".offline"); err != nil {
				t.Fatal(err)
			}
			enter()
			if m.conn != nil || m.batch != nil || !m.isErr || !strings.Contains(m.status, "hosts.yaml") || len(m.all) != 2 || m.filter.Value() != filter || m.isMarked("web2") == typed {
				t.Fatalf("inventory unavailable: %d rows, filter %q, marks %v, status %q", len(m.all), m.filter.Value(), m.marked, m.status)
			}
			if err := os.Rename(path+".offline", path); err != nil {
				t.Fatal(err)
			}
			if mode == "changed on return" {
				f.Find("web2").Host = "192.0.2.3"
				save()
			}
			enter()
			if mode == "changed on return" {
				if m.conn != nil || m.batch != nil || !strings.Contains(m.status, "changed") || len(m.marked) != 0 {
					t.Fatal("retry accepted a changed destination")
				}
				return
			}
			want := "192.0.2.2"
			if typed {
				want = "192.0.2.1:2222"
			}
			if m.conn == nil || m.conn.s == nil || m.conn.s.PreparedAddress() != want {
				t.Fatalf("retry did not open %q: %s", want, m.status)
			}
		})
	}
}

func TestSelectionEmptyInventory(t *testing.T) {
	setup(t, "lab", "other")
	if err := os.Remove(paths.HostsFile("other")); err != nil {
		t.Fatal(err)
	}
	f := &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if err := config.SaveHosts("lab", &config.HostsFile{}); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || m.batch != nil || !m.isErr || len(m.marked) != 0 || len(m.all) != 0 {
		t.Fatal("did not refresh after a valid deletion")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.tenant != "other" || m.isErr || len(m.all) != 0 {
		t.Fatalf("expected empty tenant: %s", m.status)
	}
	m.Update(digitKey("/user@192.0.2.2"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.conn.s == nil || m.conn.s.Target() != "user@192.0.2.2" {
		t.Fatalf("first login blocked: %s", m.status)
	}
}

func TestSelectionAfterFirstInventory(t *testing.T) {
	setup(t, "lab")
	if err := os.Remove(paths.HostsFile("lab")); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	if m.isErr || len(m.all) != 0 {
		t.Fatalf("expected empty tenant: %s", m.status)
	}
	f := &config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1"},
		{Name: "web2", Host: "192.0.2.2"},
	}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	if err := m.reload(""); err != nil {
		t.Fatal(err)
	}
	m.Update(digitKey("/web"))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.conn.s == nil || m.conn.s.Host != "web2" {
		t.Fatalf("did not open the selected row: %s", m.status)
	}
}

func TestSelectionMissingEmptyInventory(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	const address = "user@192.0.2.2"
	m.Update(digitKey("/" + address))
	if err := os.Remove(paths.HostsFile("lab")); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn != nil || m.batch != nil || !m.isErr || !strings.Contains(m.status, "hosts.yaml") || m.filter.Value() != address {
		t.Fatalf("missing inventory allowed login or cleared the address: %s", m.status)
	}
	if err := config.SaveHosts("lab", &config.HostsFile{}); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.conn.s == nil || m.conn.s.Target() != address {
		t.Fatalf("retry blocked: %s", m.status)
	}
}
