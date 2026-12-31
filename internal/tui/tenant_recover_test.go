package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func breakHosts(t *testing.T, tenant string) {
	t.Helper()
	if err := os.WriteFile(paths.HostsFile(tenant), []byte("hosts: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkLoadError(t *testing.T, m *model, tenant string) {
	t.Helper()
	if m.tenant != tenant || !m.isErr || !strings.Contains(m.status, paths.HostsFile(tenant)) {
		t.Fatalf("tenant %s, status %q, error %v", m.tenant, m.status, m.isErr)
	}
}

func TestTenantLoadErrorUntilRepaired(t *testing.T) {
	setup(t, "global", "lab")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.10"}); err != nil {
		t.Fatal(err)
	}
	valid, err := os.ReadFile(paths.HostsFile("lab"))
	if err != nil {
		t.Fatal(err)
	}
	breakHosts(t, "lab")
	m := New(Options{Tenant: "global"}).(*model)

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	checkLoadError(t, m, "lab")
	m.Update(statusExpireMsg{m.statusGen})
	checkLoadError(t, m, "lab")

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	checkStatus(t, m, "tenant global", false)

	if err := os.WriteFile(paths.HostsFile("lab"), valid, 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	checkStatus(t, m, "tenant lab", false)
	if m.selected() == nil || m.selected().Name != "web" {
		t.Fatalf("hosts after the repair: %v", m.shown)
	}
}

func TestTenantLoadErrorFromSessionTab(t *testing.T) {
	for _, tc := range []struct {
		name, label string
		menu        func(*model) overlay
	}{
		{"tenant menu", "  lab", (*model).tenantMenu},
		{"tab menu", "  lab · host list", (*model).tabMenu},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "global", "lab")
			breakHosts(t, "lab")
			m := New(Options{Tenant: "global"}).(*model)
			tb := &tab{tenant: "global", root: &node{p: &pane{}}}
			m.insertTab(tb)
			m.switchTab(m.tabIndex(tb))
			if m.active == 0 {
				t.Fatal("session tab is not shown")
			}
			runMenuItem(t, m, tc.menu(m), tc.label)
			checkLoadError(t, m, "lab")
			if m.active != 0 {
				t.Fatalf("active tab %d, want the host list", m.active)
			}
		})
	}
}
