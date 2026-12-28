package tui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

const brokenGlobal = "current: global\nstats: wrong\n"

func breakCurrent(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(paths.GlobalConfig(), []byte(brokenGlobal), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newSaveTestModel(t *testing.T) *model {
	t.Helper()
	setup(t, "global", "lab")
	if err := app.UseTenant("global"); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "global"}).(*model)
	t.Cleanup(m.shutdown)
	breakCurrent(t)
	return m
}

func checkUnsaved(t *testing.T, m *model, tenant string) {
	t.Helper()
	if m.tenant != tenant || !m.isErr || !strings.HasPrefix(m.status, "not saved as current ("+tenant+"), ") {
		t.Fatalf("switch to %s with broken config.yaml: tenant %q, status %q (error %v)", tenant, m.tenant, m.status, m.isErr)
	}
	if got, err := os.ReadFile(paths.GlobalConfig()); err != nil || string(got) != brokenGlobal {
		t.Fatalf("config.yaml changed: %q, %v", got, err)
	}
}

func TestTenantSwitchKeysShowUnsavedCurrentError(t *testing.T) {
	m := newSaveTestModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	checkUnsaved(t, m, "lab")
}

func TestTenantMenuShowsUnsavedCurrentError(t *testing.T) {
	m := newSaveTestModel(t)
	for _, it := range m.tenantMenu().(*menu).items {
		if it.label == "  lab" {
			it.run(m)
		}
	}
	checkUnsaved(t, m, "lab")
}

func TestTenantDeleteKeepsUnsavedCurrentError(t *testing.T) {
	setup(t, "global", "lab")
	if err := app.UseTenant("lab"); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	if err := os.WriteFile(paths.GlobalConfig(), []byte("current: lab\nstats: wrong\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.afterTenantDelete("lab")
	if m.tenant != config.DefaultTenant || !m.isErr || !strings.HasPrefix(m.status, "not saved as current ("+config.DefaultTenant+"), ") || !strings.HasSuffix(m.status, "deleted tenant lab") {
		t.Fatalf("delete with broken config.yaml: tenant %q, status %q (error %v)", m.tenant, m.status, m.isErr)
	}
}

func TestTenantSwitchAfterFixSavesCurrent(t *testing.T) {
	m := newSaveTestModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if err := os.WriteFile(paths.GlobalConfig(), []byte("current: global\nstats: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.setStatus("", false)
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.isErr || m.tenant != "global" {
		t.Fatalf("switch with valid config.yaml: tenant %q, status %q (error %v)", m.tenant, m.status, m.isErr)
	}
	if got := config.CurrentTenant(""); got != m.tenant {
		t.Fatalf("saved current %q, active tenant %q", got, m.tenant)
	}
}
