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

func toolsModel(t *testing.T, cfg string) *model {
	t.Helper()
	setup(t, "dev", "lab")
	if cfg != "" {
		path := paths.UserSSHConfig()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "dev"}).(*model)
	t.Cleanup(m.shutdown)
	return m
}

func openTools(t *testing.T, m *model, include string) *menu {
	t.Helper()
	m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	u := m.ov.(*menu)
	var labels []string
	for _, item := range u.items {
		labels = append(labels, item.label)
	}
	want := []string{"import hosts from ~/.ssh/config into dev", include, "doctor"}
	if u.cur != 0 || !slices.Equal(labels, want) {
		t.Fatalf("cursor %d, tools %q", u.cur, labels)
	}
	return u
}

func TestToolsImport(t *testing.T) {
	m := toolsModel(t, "Include other\nHost web db\nHost web\n  UnknownOption yes\n")
	u := openTools(t, m, "add Include to ~/.ssh/config")
	m.tenant = "lab"
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
		t.Fatal("unexpected import command")
	}
	report := m.ov.(*text)
	want := []string{
		"added 2, skipped 1", "added: web, db", "skipped: web (name exists)",
		"warning: line 1: Include other not followed", "warning: option UnknownOption skipped",
	}
	if report.ttl != "import" || len(report.lines) != len(want)+1 || !slices.Equal(report.lines[:len(want)], want) {
		t.Fatalf("import report %q", report.lines)
	}
	if !strings.HasPrefix(report.lines[len(want)], "warning: ssh_config generated without broken tenants") || !m.isErr {
		t.Fatalf("warning or reload error missing: %q, status %q", report.lines, m.status)
	}
	if hosts, err := app.Hosts("dev"); err != nil || len(hosts) != 2 {
		t.Fatalf("dev hosts %v, error %v", hosts, err)
	}
}

func TestToolsImportMissingInventory(t *testing.T) {
	for _, missing := range []string{"file", "tenant"} {
		t.Run(missing, func(t *testing.T) {
			m := toolsModel(t, "Host app\n  HostName 192.0.2.5\n")
			path := paths.HostsFile("dev")
			if err := app.AddHost("dev", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			if err := m.reload(""); err != nil {
				t.Fatal(err)
			}
			u := openTools(t, m, "add Include to ~/.ssh/config")
			if missing == "tenant" {
				path = paths.TenantDir("dev")
			}
			if err := os.Rename(path, path+".offline"); err != nil {
				t.Fatal(err)
			}
			u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			checkImportConflict(t, m, path)
			if err := os.Rename(path+".offline", path); err != nil {
				t.Fatal(err)
			}
			u = openTools(t, m, "add Include to ~/.ssh/config")
			u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			f := hostsOf(t, "dev")
			if f.Find("alpha") == nil || f.Find("app") == nil {
				t.Fatalf("retry failed: %q", m.status)
			}
		})
	}
}

func checkImportConflict(t *testing.T, m *model, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("import recreated %s: %v", path, err)
	}
	if !m.isErr || m.ov != nil || len(m.all) != 1 || m.all[0].Name != "alpha" {
		t.Fatalf("missing conflict or lost host list: %q", m.status)
	}
	aliases, err := os.ReadFile(paths.GeneratedSSHConfig())
	if err != nil || !strings.Contains(string(aliases), "dev.alpha") || strings.Contains(string(aliases), "dev.app") {
		t.Fatalf("aliases after failed import: %q, %v", aliases, err)
	}
}

func TestToolsFirstImportWithoutInventory(t *testing.T) {
	m := toolsModel(t, "Host app\n  HostName 192.0.2.5\n")
	if err := os.Remove(paths.HostsFile("lab")); err != nil {
		t.Fatal(err)
	}
	if err := m.enterTenant("lab"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.isErr || hostsOf(t, "lab").Find("app") == nil {
		t.Fatalf("first import failed: %q", m.status)
	}
}

func TestToolsMissingConfig(t *testing.T) {
	m := toolsModel(t, "")
	u := openTools(t, m, "add Include to ~/.ssh/config")
	_, err := os.ReadFile(paths.UserSSHConfig())
	if !os.IsNotExist(err) {
		t.Fatalf("expected missing config, got %v", err)
	}
	if u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || m.ov != nil {
		t.Fatal("failed import opened a report or returned a command")
	}
	checkStatus(t, m, err.Error(), true)
}

func TestToolsInclude(t *testing.T) {
	const cfg = "Host web\n  HostName 192.0.2.1\n"
	m := toolsModel(t, cfg)
	for _, tc := range []struct {
		label, prompt string
		key           tea.KeyPressMsg
		included      bool
	}{
		{"add Include to ~/.ssh/config", "ssh dev.web1", tea.KeyPressMsg{Code: tea.KeyEnter}, false},
		{"add Include to ~/.ssh/config", "ssh dev.web1", digitKey("Y"), true},
		{"remove Include from ~/.ssh/config", "ssh lab.web1", digitKey("n"), true},
		{"remove Include from ~/.ssh/config", "ssh lab.web1", digitKey("y"), false},
	} {
		u := openTools(t, m, tc.label)
		u.cur = 1
		before := app.HasInclude()
		if u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || app.HasInclude() != before {
			t.Fatal("Include changed before confirmation")
		}
		c := m.ov.(*confirm)
		if c.ttl != "Include" || c.text[1] != "  "+app.IncludeLine() || !strings.Contains(c.text[2], tc.prompt) {
			t.Fatalf("unexpected prompt %q", c.text)
		}
		if c.update(m, tc.key) != nil || m.ov != nil || app.HasInclude() != tc.included {
			t.Fatalf("unexpected result for %s, %s", tc.label, tc.key)
		}
		checkIncludeStatus(t, m, before, tc.included, cfg)
	}
}

func checkIncludeStatus(t *testing.T, m *model, before, after bool, cfg string) {
	t.Helper()
	switch {
	case before == after:
		checkStatus(t, m, "cancelled", false)
	case after:
		backup, ok := strings.CutPrefix(m.status, "Include added; backup ")
		if !ok || m.isErr || !strings.HasPrefix(backup, paths.UserSSHConfig()+".sx-backup-") {
			t.Fatalf("unexpected backup status %q", m.status)
		}
		if data, err := os.ReadFile(backup); err != nil || string(data) != cfg {
			t.Fatalf("backup contents %q, error %v", data, err)
		}
	default:
		checkStatus(t, m, "Include removed from ~/.ssh/config", false)
	}
}

func TestToolsDoctor(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := toolsModel(t, "")
	u := openTools(t, m, "add Include to ~/.ssh/config")
	u.cur = 2
	if u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
		t.Fatal("unexpected doctor command")
	}
	report := m.ov.(*text)
	if report.ttl != "doctor" || len(report.lines) < 3 ||
		!strings.HasPrefix(report.lines[0], stErr.Render("warn")+" ssh          ssh not found") ||
		!strings.HasPrefix(report.lines[1], stErr.Render("warn")+" include      ~/.ssh/config does not include sx hosts") ||
		!strings.HasPrefix(report.lines[2], stOK.Render("ok  ")+" ssh_config   ") {
		t.Fatalf("doctor report %q", report.lines)
	}
}
