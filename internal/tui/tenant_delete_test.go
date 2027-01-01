package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestTenantDeleteConfirmation(t *testing.T) {
	for _, change := range []string{"unchanged", "missing", "replaced"} {
		t.Run(change, func(t *testing.T) {
			setup(t, "global", "lab")
			m := New(Options{Tenant: "lab"}).(*model)
			defer m.shutdown()
			runMenuItem(t, m, m.tenantMenu(), "delete tenant lab…")
			if _, ok := m.ov.(*confirm); !ok {
				t.Fatal("missing confirmation")
			}
			if change == "unchanged" {
				m.Update(digitKey("y"))
				if config.TenantExists("lab") || m.tenant != "global" || m.isErr {
					t.Fatalf("failed to remove original tenant: %q", m.status)
				}
				return
			}
			if err := os.Rename(paths.TenantDir("lab"), filepath.Join(paths.ConfigRoot(), "old")); err != nil {
				t.Fatal(err)
			}
			if change == "missing" {
				m.Update(digitKey("y"))
				if !m.isErr || config.TenantExists("lab") {
					t.Fatalf("missing tenant: %q", m.status)
				}
				return
			}
			checkReplacementTenant(t, m)
		})
	}
}

func checkReplacementTenant(t *testing.T, m *model) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(config.CreateTenant("lab"))
	must(app.AddHost("lab", config.Host{Name: "new", Host: "new.example.com", Auth: "password"}))
	m.master = "synthetic master"
	must(app.SetPassword("lab", m.master, "new", "synthetic password"))
	must(os.MkdirAll(paths.TenantState("lab"), 0700))
	must(os.WriteFile(paths.HistoryFile("lab"), []byte("history"), 0600))
	saved := map[string][]byte{}
	for _, path := range []string{paths.HostsFile("lab"), paths.HistoryFile("lab"), paths.VaultFile()} {
		data, err := os.ReadFile(path)
		must(err)
		saved[path] = data
	}
	if cmd := m.ov.update(m, digitKey("y")); cmd != nil {
		t.Error("stale confirmation scheduled follow-up work")
	}
	if !m.isErr || m.tenant != "lab" || m.ov != nil {
		t.Errorf("expected deletion conflict, got %q", m.status)
	}
	for path, data := range saved {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
			t.Errorf("%s changed after stale confirmation: %v", filepath.Base(path), err)
		}
	}
}
