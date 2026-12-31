package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestSelectionInventoryReload(t *testing.T) {
	for _, mode := range []string{"missing", "malformed", "marked", "restored with changes"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{Defaults: config.Preset{Port: 2222}, Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			marked := mode == "marked"
			if marked {
				m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			}
			const address = "user@192.0.2.3"
			m.Update(digitKey("/" + address))
			path := paths.HostsFile("lab")
			if marked {
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if mode == "malformed" {
				if err := os.WriteFile(path, []byte("hosts: ["), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.reload(""); err == nil || len(m.all) != 1 || m.isMarked("web") != marked || m.filter.Value() != address {
				t.Error("refresh discarded the loaded inventory or selection")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.conn != nil || m.batch != nil || !m.isErr || m.filter.Value() != address {
				t.Fatal("attempted login without the displayed defaults")
			}
			if mode == "restored with changes" {
				f.Defaults.Port = 22
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if mode == "restored with changes" {
				if !m.isErr || m.conn != nil || m.batch != nil {
					t.Fatal("accepted a changed default port")
				}
				return
			}
			if m.conn == nil || m.conn.s == nil {
				t.Fatalf("retry blocked: %s", m.status)
			}
			if marked {
				if m.conn.s.PreparedAddress() != "192.0.2.1:2222" {
					t.Fatal("lost the marked host or its port")
				}
				return
			}
			checkTypedRetry(t, m.conn.s, address)
		})
	}
}

func TestSelectionInventoryUnavailableAtStart(t *testing.T) {
	for _, mode := range []string{"dangling before open", "dangling after open", "directory removed", "switch tenant"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab", "other")
			path := paths.HostsFile("lab")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			link := func() {
				if err := os.Symlink(filepath.Join(t.TempDir(), "offline"), path); err != nil {
					t.Fatal(err)
				}
			}
			tenant := "lab"
			if mode == "dangling before open" {
				link()
			}
			if mode == "switch tenant" {
				tenant = "other"
				if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}); err != nil {
					t.Fatal(err)
				}
				link()
			}
			m := New(Options{Tenant: tenant}).(*model)
			t.Cleanup(m.shutdown)
			switch mode {
			case "directory removed":
				if err := os.Rename(paths.TenantDir("lab"), paths.TenantDir("lab")+".offline"); err != nil {
					t.Fatal(err)
				}
			case "dangling after open":
				link()
			case "dangling before open":
				if !m.isErr {
					t.Error("expected unavailable inventory on startup")
				}
			case "switch tenant":
				if err := m.enterTenant("lab"); err == nil || len(m.all) != 0 || m.tenant != "lab" {
					t.Error("expected a failed load without rows from the previous tenant")
				}
			}
			m.Update(digitKey("/user@192.0.2.2"))
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.conn != nil || m.batch != nil || !m.isErr {
				t.Fatal("accepted first login without an available tenant")
			}
		})
	}
}

func checkTypedRetry(t *testing.T, s *app.Session, address string) {
	t.Helper()
	const probe = `#!/bin/sh
case " $* " in *" -G "*) echo 'controlpath none'; exit 0 ;; esac
echo "$@"
`
	if err := os.WriteFile(app.SSHProg, []byte(probe), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code, err := s.Run(t.Context(), nil, &out, &stderr, false); err != nil || code != 0 {
		t.Fatalf("retry: %d %v", code, err)
	}
	if s.Target() != address || !strings.Contains(out.String(), "Port=2222 ") {
		t.Fatalf("unexpected SSH arguments: %s", out.String())
	}
}
