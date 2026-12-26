package config

import (
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestValidateTenant(t *testing.T) {
	full := strings.Repeat("a", 32)
	for _, name := range []string{"a", "0", "9-lab", full} {
		if err := ValidateTenant(name); err != nil {
			t.Errorf("ValidateTenant(%q) = %v", name, err)
		}
	}
	for _, name := range []string{"", "-lab", "Lab", "a_b", "a.b", "a/b", "a b", full + "b"} {
		t.Run(name, func(t *testing.T) {
			checkError(t, ValidateTenant(name), `invalid tenant name "`+name+`": use [a-z0-9-], up to 32 chars`)
		})
	}
}

func TestTenants(t *testing.T) {
	configHome(t)
	if got := Tenants(); len(got) != 0 {
		t.Fatalf("no tenant directory: %q", got)
	}
	for _, name := range []string{"web", "Bad", "lab-1", ".hidden", "2", "bad_name"} {
		if err := os.MkdirAll(paths.TenantDir(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, paths.TenantDir("file"), "data")
	if got, want := Tenants(), []string{"2", "lab-1", "web"}; !slices.Equal(got, want) {
		t.Errorf("Tenants = %q, want %q", got, want)
	}
}

func TestInvalidTenant(t *testing.T) {
	configHome(t)
	const want = `invalid tenant name "Bad": use [a-z0-9-], up to 32 chars`
	checkError(t, CreateTenant("Bad"), want)
	checkMissing(t, paths.TenantDir("Bad"))
	writeFile(t, paths.HostsFile("Bad"), "hosts: []\n")
	writeFile(t, paths.HistoryFile("Bad"), "history")
	checkError(t, EnsureTenant("Bad"), want)
	checkError(t, RemoveTenant("Bad"), want)
	checkFile(t, paths.HostsFile("Bad"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("Bad"), "history")
}

func TestCreateTenant(t *testing.T) {
	configHome(t)
	if err := CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.HostsFile("lab"), "# sx hosts for tenant lab. Secrets are never stored here.\nversion: 1\nhosts: []\n")
	const data = "hosts: [{name: web, host: example.com}]\n"
	writeFile(t, paths.HostsFile("lab"), data)
	if err := CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.HostsFile("lab"), data)
}

func TestCreateTenantBlocked(t *testing.T) {
	configHome(t)
	path := paths.TenantDir("lab")
	writeFile(t, path, "occupied")
	if err := CreateTenant("lab"); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("CreateTenant = %v, want ENOTDIR", err)
	}
	checkFile(t, path, "occupied")
}

func TestEnsureTenant(t *testing.T) {
	configHome(t)
	if err := os.MkdirAll(paths.TenantDir("lab"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := EnsureTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkMissing(t, paths.HostsFile("lab"))
	if err := EnsureTenant("global"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.HostsFile("global"), "# sx hosts for tenant global. Secrets are never stored here.\nversion: 1\nhosts: []\n")
	err := EnsureTenant("other")
	checkError(t, err, `tenant "other" not found`)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("%v does not wrap ErrNotFound", err)
	}
	checkMissing(t, paths.TenantDir("other"))
}

func TestRemoveTenant(t *testing.T) {
	configHome(t)
	for _, name := range []string{"lab", "web"} {
		writeFile(t, paths.HostsFile(name), "hosts: []\n")
		writeFile(t, paths.HistoryFile(name), "history")
	}
	if err := RemoveTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkMissing(t, paths.TenantDir("lab"))
	checkMissing(t, paths.TenantState("lab"))
	checkFile(t, paths.HostsFile("web"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("web"), "history")
}

func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	})
}

func TestRemoveTenantConfigError(t *testing.T) {
	configHome(t)
	if err := os.MkdirAll(paths.TenantDir("lab"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.HistoryFile("lab"), "history")
	readOnlyDir(t, paths.TenantsDir())
	if err := RemoveTenant("lab"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("RemoveTenant = %v, want permission denied", err)
	}
	checkFile(t, paths.HistoryFile("lab"), "history")
}

func TestMigrateDefaultSkipped(t *testing.T) {
	for _, tc := range []struct {
		name           string
		legacy, global bool
		data           string
	}{
		{"no tenant", false, false, "current: default\n"},
		{"global exists", true, true, "current: default\n"},
		{"type error", true, false, "stats: []\ncurrent: default\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			writeFile(t, paths.GlobalConfig(), tc.data)
			writeFile(t, paths.HistoryFile("default"), "old state")
			if tc.legacy {
				writeFile(t, paths.HostsFile("default"), "old hosts")
			}
			if tc.global {
				writeFile(t, paths.HostsFile("global"), "new hosts")
			}
			if moved, err := MigrateDefault(); moved || err != nil {
				t.Fatalf("MigrateDefault = %v, %v, want false, nil", moved, err)
			}
			checkFile(t, paths.GlobalConfig(), tc.data)
			checkFile(t, paths.HistoryFile("default"), "old state")
			checkMissing(t, paths.TenantState("global"))
			if tc.legacy {
				checkFile(t, paths.HostsFile("default"), "old hosts")
			}
			if tc.global {
				checkFile(t, paths.HostsFile("global"), "new hosts")
			} else {
				checkMissing(t, paths.TenantDir("global"))
			}
		})
	}
}

func TestMigrateDefault(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.HistoryFile("default"), "old state")
	writeFile(t, paths.GlobalConfig(), "current: default\nstats: false\n")
	before, err := os.Stat(paths.TenantDir("default"))
	if err != nil {
		t.Fatal(err)
	}
	if moved, err := MigrateDefault(); !moved || err != nil {
		t.Fatalf("MigrateDefault = %v, %v, want true, nil", moved, err)
	}
	after, err := os.Stat(paths.TenantDir("global"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("tenant directory was not renamed: %v", err)
	}
	checkMissing(t, paths.TenantDir("default"))
	checkMissing(t, paths.TenantState("default"))
	checkFile(t, paths.HostsFile("global"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("global"), "old state")
	checkFile(t, paths.GlobalConfig(), "current: global\nstats: false\n")
}

func TestMigrateDefaultExistingState(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.HistoryFile("default"), "old state")
	writeFile(t, paths.HistoryFile("global"), "new state")
	writeFile(t, paths.GlobalConfig(), "current: lab\n")
	if moved, err := MigrateDefault(); !moved || err != nil {
		t.Fatalf("MigrateDefault = %v, %v, want true, nil", moved, err)
	}
	checkMissing(t, paths.TenantDir("default"))
	checkFile(t, paths.HostsFile("global"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("default"), "old state")
	checkFile(t, paths.HistoryFile("global"), "new state")
	checkFile(t, paths.GlobalConfig(), "current: lab\n")
}

func TestMigrateDefaultRenameError(t *testing.T) {
	for _, tc := range []struct {
		name  string
		moved bool
	}{
		{"config", false},
		{"state", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			writeFile(t, paths.HostsFile("default"), "hosts: []\n")
			writeFile(t, paths.HistoryFile("default"), "old state")
			if tc.name == "state" {
				readOnlyDir(t, paths.StateRoot())
			} else {
				readOnlyDir(t, paths.TenantsDir())
			}
			moved, err := MigrateDefault()
			if moved != tc.moved || !errors.Is(err, os.ErrPermission) {
				t.Fatalf("MigrateDefault = %v, %v, want %v, permission denied", moved, err, tc.moved)
			}
			if tc.moved {
				checkFile(t, paths.HostsFile("global"), "hosts: []\n")
				checkMissing(t, paths.TenantDir("default"))
			} else {
				checkFile(t, paths.HostsFile("default"), "hosts: []\n")
				checkMissing(t, paths.TenantDir("global"))
			}
			checkFile(t, paths.HistoryFile("default"), "old state")
			checkMissing(t, paths.TenantState("global"))
			checkMissing(t, paths.GlobalConfig())
		})
	}
}

func TestRemoveTenantPreservesSharedSnapshots(t *testing.T) {
	configHome(t)
	const tenant = "resurrect"
	writeFile(t, paths.HostsFile(tenant), "hosts: []\n")
	writeFile(t, paths.HistoryFile(tenant), "history")
	snapshot := paths.ResurrectDir() + "/snap-20260101T000000.000000000Z.age"
	writeFile(t, snapshot, "saved tabs")
	if err := RemoveTenant(tenant); err != nil {
		t.Fatal(err)
	}
	checkMissing(t, paths.TenantDir(tenant))
	checkMissing(t, paths.HistoryFile(tenant))
	checkFile(t, snapshot, "saved tabs")
}

func TestMigrateDefaultStateErrorUpdatesCurrent(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.HistoryFile("default"), "history")
	writeFile(t, paths.GlobalConfig(), "current: default\nstats: false\n")
	readOnlyDir(t, paths.StateRoot())
	if moved, err := MigrateDefault(); !moved || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("MigrateDefault = %v, %v, want true, permission denied", moved, err)
	}
	checkFile(t, paths.HostsFile("global"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("default"), "history")
	checkFile(t, paths.GlobalConfig(), "current: global\nstats: false\n")
	if err := os.Chmod(paths.StateRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateDefault(); err != nil {
		t.Fatal(err)
	}
	if tenant, err := RecordedTenant(); tenant != "global" || err != nil {
		t.Errorf("RecordedTenant = %q, %v, want global", tenant, err)
	}
}

func TestMigrateDefaultSaveErrorRetries(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.HistoryFile("default"), "history")
	writeFile(t, paths.GlobalConfig(), "current: default\n")
	moved, err := migrateDefault(func(global) error { return syscall.ENOSPC })
	if moved || !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("migration = %v, %v", moved, err)
	}
	checkFile(t, paths.GlobalConfig(), "current: default\n")
	checkFile(t, paths.HostsFile("default"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("default"), "history")
	if moved, err = MigrateDefault(); !moved || err != nil {
		t.Fatalf("retry = %v, %v", moved, err)
	}
	checkFile(t, paths.GlobalConfig(), "current: global\n")
	checkFile(t, paths.HostsFile("global"), "hosts: []\n")
	checkFile(t, paths.HistoryFile("global"), "history")
}

func TestMigrateDefaultRollbackConflict(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.GlobalConfig(), "current: default\n")
	moved, err := migrateDefault(func(global) error {
		writeFile(t, paths.HostsFile("default"), "new tenant\n")
		return syscall.ENOSPC
	})
	if !moved || !errors.Is(err, syscall.ENOSPC) || !strings.Contains(err.Error(), "undo rename") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("migration = %v, %v", moved, err)
	}
	checkFile(t, paths.HostsFile("default"), "new tenant\n")
	checkFile(t, paths.HostsFile("global"), "hosts: []\n")
}

func TestCurrentTenantInvalidDirectory(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("Invalid"), "hosts: []\n")
	for _, name := range []string{".", "..", "Invalid"} {
		writeFile(t, paths.GlobalConfig(), "current: "+name+"\n")
		if got := CurrentTenant(""); got != DefaultTenant {
			t.Errorf("current %q: got %q", name, got)
		}
		if got := CurrentTenant(name); got != name {
			t.Errorf("explicit %q changed to %q", name, got)
		}
		if got, err := RecordedTenant(); err == nil || got != "" {
			t.Errorf("command accepted %q: %q, %v", name, got, err)
		}
	}
}
