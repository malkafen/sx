package app

import (
	"errors"
	"os"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestDefaultTenantWithSharedVault(t *testing.T) {
	setup(t)
	const master = "synthetic master"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(CreateTenant("global"))
	must(config.CreateTenant("default"))
	must(UseTenant("default"))
	must(AddHost("default", config.Host{Name: "alpha", Host: "192.0.2.1"}))
	must(SetPassword("default", master, "alpha", "first"))
	must(os.RemoveAll(paths.TenantDir("global")))
	vault.Forget()
	moved, err := config.MigrateDefault()
	must(err)
	if moved || config.CurrentTenant("") != "default" || !TenantExists("default") || TenantExists("global") {
		t.Error("renamed a tenant with a locked shared vault")
	}
	must(AddHost("lab", config.Host{Name: "beta", Host: "192.0.2.2"}))
	must(SetPassword("lab", master, "beta", "second"))
	vault.Forget()
	a, err := Passwords("default", master, []string{"alpha"})
	must(err)
	b, err := Passwords("lab", master, []string{"beta"})
	must(err)
	if a["alpha"] != "first" || b["beta"] != "second" {
		t.Fatal("stored passwords unavailable after a second write")
	}
}

func TestDefaultTenantWithUnavailableVault(t *testing.T) {
	setup(t)
	if err := config.CreateTenant("default"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("unavailable", paths.VaultFile()); err != nil {
		t.Fatal(err)
	}
	if moved, err := config.MigrateDefault(); moved || err != nil || !TenantExists("default") {
		t.Fatalf("migration with a dangling vault symlink: moved=%v, err=%v", moved, err)
	}
}

func TestDefaultTenantConcurrentFirstPassword(t *testing.T) {
	setup(t)
	const master = "synthetic master"
	if err := config.CreateTenant("default"); err != nil {
		t.Fatal(err)
	}
	if err := AddHost("default", config.Host{Name: "alpha", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	save := make(chan error, 1)
	go func() { save <- SetPassword("default", master, "alpha", "first") }()
	moved, err := MigrateDefault(t.Context())
	saveErr := <-save
	if err != nil {
		t.Fatal(err)
	}
	if moved {
		if !errors.Is(saveErr, config.ErrNotFound) || !TenantExists("global") || TenantExists("default") || VaultExists() {
			t.Fatalf("unexpected state after migration: %v", saveErr)
		}
		return
	}
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	vault.Forget()
	a, err := Passwords("default", master, []string{"alpha"})
	if err != nil || a["alpha"] != "first" || TenantExists("global") {
		t.Fatalf("lost concurrently saved password: %v", err)
	}
}
