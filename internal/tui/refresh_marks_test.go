package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestImportDropsObsoleteMarks(t *testing.T) {
	for _, mode := range []string{"deleted", "reassigned"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			web := config.Host{Name: "web", Host: "192.0.2.2"}
			for _, h := range []config.Host{{Name: "db", Host: "192.0.2.1"}, web} {
				if err := app.AddHost("lab", h); err != nil {
					t.Fatal(err)
				}
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(digitKey("  "))
			if len(m.marked) != 2 {
				t.Fatal("expected two marks")
			}
			if mode == "deleted" {
				if err := app.RemoveHost("lab", "web"); err != nil {
					t.Fatal(err)
				}
			} else {
				next := web
				next.Host = "192.0.2.99"
				if err := app.UpdateHost("lab", web, next); err != nil {
					t.Fatal(err)
				}
			}
			file := paths.UserSSHConfig()
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"cache", "web"} {
				if err := os.WriteFile(file, []byte("Host "+name+"\n HostName 192.0.2.99\n"), 0600); err != nil {
					t.Fatal(err)
				}
				m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
				if !slices.ContainsFunc(m.all, func(h app.HostView) bool { return h.Name == name && h.Host.Host == "192.0.2.99" }) {
					t.Fatalf("missing %s after import", name)
				}
				if !slices.Equal(m.marked, []string{"db"}) {
					t.Errorf("after importing %s, marks = %v", name, m.marked)
				}
			}
		})
	}
}

func TestRefreshMarkedRoutes(t *testing.T) {
	setup(t, "lab")
	f := &config.HostsFile{Hosts: []config.Host{
		{Name: "db", Host: "192.0.2.1"},
		{Name: "web", Host: "192.0.2.2", Jump: "gate"},
		{Name: "gate", Host: "192.0.2.3"},
	}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.toggleMark("web")
	m.toggleMark("db")
	m.showFilter("gate")
	f.Find("db").Note = "new note"
	f.Find("gate").Port = 2222
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	if err := m.reload(""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.marked, []string{"db"}) {
		t.Fatalf("marks after jump change: %v", m.marked)
	}
}

func TestMarksAfterHostFormSave(t *testing.T) {
	for _, tc := range []struct {
		mode, source, target string
		want                 []string
	}{
		{"rename", "web", "site", []string{"site", "gate"}},
		{"gateway", "gate", "jump", []string{"web", "jump"}},
		{"default gateway", "gate", "jump", []string{"web", "jump"}},
		{"concurrent gateway", "web", "site", nil},
		{"concurrent defaults", "web", "site", nil},
		{"same destination", "web", "site", []string{"site", "gate"}},
		{"different destination", "web", "site", []string{"site", "gate"}},
		{"port", "web", "web", []string{"gate"}},
		{"port and name", "web", "site", []string{"gate"}},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := &config.HostsFile{Hosts: []config.Host{
				{Name: "web", Host: "192.0.2.1", Jump: "gate"},
				{Name: "gate", Host: "192.0.2.2"},
			}}
			if tc.mode == "default gateway" {
				f.Hosts[0].Jump, f.Defaults.Jump = "", "gate"
			}
			if strings.HasSuffix(tc.mode, "destination") {
				site := f.Hosts[0]
				site.Name = "site"
				if tc.mode == "different destination" {
					site.Host = "192.0.2.3"
				}
				f.Hosts = append(f.Hosts, site)
			}
			m, form := editMarkedHost(t, f, tc.source)
			switch tc.mode {
			case "concurrent gateway":
				f.Find("gate").Port = 2222
			case "concurrent defaults":
				f.Defaults.User = "deploy"
			case "same destination", "different destination":
				f.Hosts = slices.DeleteFunc(f.Hosts, func(h config.Host) bool { return h.Name == "site" })
			case "port", "port and name":
				form.in[fPort].SetValue("2222")
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			form.in[fName].SetValue(tc.target)
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if m.ov != nil || !slices.Equal(m.marked, tc.want) {
				t.Fatalf("marks %q, want %q, save error %q", m.marked, tc.want, form.err)
			}
		})
	}
}

func editMarkedHost(t *testing.T, f *config.HostsFile, name string) (*model, *hostForm) {
	t.Helper()
	setup(t, "lab")
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.toggleMark("web")
	m.toggleMark("gate")
	if f.Find("site") != nil {
		m.toggleMark("site")
	}
	m.clearFilter(name)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	return m, m.ov.(*hostForm)
}
