package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestVaultKeepsUnavailableTenant(t *testing.T) {
	for _, kind := range []string{"denied", "missing target", "missing inventory", "invalid inventory"} {
		t.Run(kind, func(t *testing.T) {
			setup(t)
			const master = "synthetic master"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(CreateTenant("global"))
			must(AddHost("global", config.Host{Name: "beta", Host: "192.0.2.2"}))
			must(AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}))
			must(SetPassword("lab", master, "alpha", "first"))

			parent := t.TempDir()
			target := filepath.Join(parent, "lab")
			must(os.Rename(paths.TenantDir("lab"), target))
			must(os.Symlink(target, paths.TenantDir("lab")))
			file := paths.HostsFile("lab")
			var restore func() error
			switch kind {
			case "denied":
				if os.Geteuid() == 0 {
					t.Skip("root bypasses directory permission checks")
				}
				must(os.Chmod(parent, 0))
				restore = func() error { return os.Chmod(parent, 0o700) }
			case "missing target":
				must(os.Rename(target, target+".away"))
				restore = func() error { return os.Rename(target+".away", target) }
			default:
				must(os.Rename(file, file+".away"))
				if kind == "invalid inventory" {
					must(os.WriteFile(file, []byte("hosts: ["), 0o600))
				}
				restore = func() error { return os.Rename(file+".away", file) }
			}
			err := SetPassword("global", master, "beta", "second")
			must(restore())
			if kind == "invalid inventory" {
				if !IsWarning(err) {
					t.Fatalf("missing alias warning for invalid inventory: %v", err)
				}
			} else {
				must(err)
			}
			vault.Forget()
			d, err := vault.Open(master)
			must(err)
			if d.Tenants["lab"]["alpha"] != "first" || d.Bindings["lab/alpha"] != "192.0.2.1" ||
				d.Tenants["global"]["beta"] != "second" {
				t.Error("lost a password or its binding during an unrelated update")
			}
			must(RemoveTenant("lab"))
			must(PruneVault(master))
			vault.Forget()
			d, err = vault.Open(master)
			must(err)
			if d.Tenants["lab"] != nil || d.Bindings["lab/alpha"] != "" || d.Tenants["global"]["beta"] != "second" {
				t.Error("expected only the removed tenant's passwords and bindings to be dropped")
			}
		})
	}
}

func TestVaultKeepsEntriesWithoutTenantList(t *testing.T) {
	setup(t)
	const master = "synthetic master"
	if err := AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", master, "alpha", "first"); err != nil {
		t.Fatal(err)
	}
	dir := paths.TenantsDir()
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := PruneVault(master); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".away", dir); err != nil {
		t.Fatal(err)
	}
	vault.Forget()
	pw, err := Passwords("lab", master, []string{"alpha"})
	if err != nil || pw["alpha"] != "first" {
		t.Fatalf("lost password during temporary outage: %v", err)
	}
}

func TestVaultTenantDirectoryCase(t *testing.T) {
	setup(t)
	const master = "synthetic master"
	if err := AddHost("lab", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", master, "alpha", "fixture"); err != nil {
		t.Fatal(err)
	}
	dir := paths.TenantDir("lab")
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".away", filepath.Join(paths.TenantsDir(), "Lab")); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	accessible := err == nil
	t.Logf("case-insensitive lookup: %t", accessible)
	if accessible {
		if err := SetPassword("lab", master, "alpha", "updated"); err != nil {
			t.Fatal(err)
		}
	} else if err := PruneVault(master); err != nil {
		t.Fatal(err)
	}
	vault.Forget()
	d, err := vault.Open(master)
	if err != nil {
		t.Fatal(err)
	}
	if accessible {
		if d.Tenants["lab"]["alpha"] != "updated" || d.Bindings["lab/alpha"] != "192.0.2.1" {
			t.Fatal("lost an accessible tenant")
		}
	} else if d.Tenants["lab"] != nil || d.Bindings["lab/alpha"] != "" {
		t.Fatal("retained a removed tenant")
	}
}
