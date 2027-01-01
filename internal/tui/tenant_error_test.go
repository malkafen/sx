package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/paths"
)

// TestSwitchToBrokenTenantKeepsLoadError: switching to a tenant whose hosts
// file does not parse keeps the load error as the status, whether by Tab,
// the tenant menu or the tab menu. A valid empty tenant is announced.
func TestSwitchToBrokenTenantKeepsLoadError(t *testing.T) {
	setup(t, "global", "empty", "lab")
	file := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "sx", "tenants", "lab", "hosts.yaml")
	if err := os.WriteFile(file, []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkBroken := func(m *model, how string) {
		t.Helper()
		if m.tenant != "lab" || !m.isErr || !strings.Contains(m.status, "hosts.yaml") {
			t.Fatalf("%s: tenant %s, status %q, error %v", how, m.tenant, m.status, m.isErr)
		}
	}

	m := New(Options{Tenant: "global"}).(*model)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	checkBroken(m, "tab")

	m = New(Options{Tenant: "global"}).(*model)
	runMenuItem(t, m, m.tenantMenu(), "  lab")
	checkBroken(m, "tenant menu")

	m = New(Options{Tenant: "global"}).(*model)
	runMenuItem(t, m, m.tabMenu(), "  lab · host list")
	checkBroken(m, "tab menu")

	m = New(Options{Tenant: "global"}).(*model)
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.tenant != "empty" || m.isErr || m.status != "tenant empty" {
		t.Fatalf("valid empty tenant: tenant %s, status %q, error %v", m.tenant, m.status, m.isErr)
	}
}

// runMenuItem runs the item of overlay o that has the given label.
func runMenuItem(t *testing.T, m *model, o overlay, label string) {
	t.Helper()
	for _, it := range o.(*menu).items {
		if it.label == label {
			it.run(m)
			return
		}
	}
	t.Fatalf("no menu item %q", label)
}

func TestTenantErrorFitsStatusLine(t *testing.T) {
	setup(t, "lab")
	file := paths.HostsFile("lab")
	if err := os.WriteFile(file, []byte("hosts: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	if !strings.Contains(m.View().Content, "hosts.yaml: yaml: line 1:") {
		t.Fatalf("missing parser diagnostic for %q", m.status)
	}
	m.Update(tea.WindowSizeMsg{Width: ansi.StringWidth(m.status) + 4, Height: 24})
	if !strings.Contains(m.View().Content, file+": yaml:") {
		t.Error("full path did not return after resize")
	}
}
