package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestNamedDefaultWithoutVault(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		setup(t)
		if err := CreateTenant("global"); err != nil {
			t.Fatal(err)
		}
		create, remove := config.CreateTenant, RemoveTenant
		if explicit {
			create = CreateTenant
			remove = func(t string) error { return os.RemoveAll(paths.TenantDir(t)) }
		}
		if err := create("default"); err != nil {
			t.Fatal(err)
		}
		if err := UseTenant("default"); err != nil {
			t.Fatal(err)
		}
		if err := remove("global"); err != nil {
			t.Fatal(err)
		}
		if moved, err := MigrateDefault(t.Context()); moved || err != nil || config.CurrentTenant("") != "default" || TenantExists("global") {
			t.Errorf("renamed modern default (explicit creation %v): moved=%v err=%v", explicit, moved, err)
		}
	}
}

type migrationContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *migrationContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestMigrationWait(t *testing.T) {
	for _, tc := range []string{"cancel", "first password"} {
		t.Run(tc, func(t *testing.T) {
			setup(t)
			if err := config.CreateTenant("default"); err != nil {
				t.Fatal(err)
			}
			if err := UseTenant("default"); err != nil {
				t.Fatal(err)
			}
			h := config.Host{Name: "alpha", Host: "192.0.2.1"}
			if err := AddHost("default", h); err != nil {
				t.Fatal(err)
			}
			history := paths.HistoryFile("default")
			if err := os.MkdirAll(filepath.Dir(history), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(history, []byte("history"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			wait := &migrationContext{Context: ctx, waiting: make(chan struct{})}
			result := make(chan error, 1)
			const master = "migration test value"
			started := false
			err := locked(func() error {
				started = true
				go func() {
					moved, err := MigrateDefault(wait)
					if moved {
						err = errors.New("unexpected rename")
					}
					result <- err
				}()
				select {
				case <-wait.waiting:
				case err := <-result:
					t.Fatalf("did not wait for lock: %v", err)
				case <-time.After(2 * time.Second):
					return errors.New("lock did not observe context")
				}
				if tc == "cancel" {
					cancel()
					select {
					case err := <-result:
						if !errors.Is(err, context.Canceled) {
							t.Errorf("migration returned %v", err)
						}
					case <-time.After(2 * time.Second):
						return errors.New("stuck waiting for lock after cancel")
					}
					return nil
				}
				return updateLocked(master, true, func(d *vault.Data) error {
					d.Set("default", h.Name, master)
					d.Bind("default", h.Name, Addr(&h))
					return nil
				})
			})
			if err != nil {
				if started {
					<-result
				}
				t.Fatal(err)
			}
			if tc == "first password" {
				if err := <-result; err != nil {
					t.Fatal(err)
				}
				vault.Forget()
				p, err := Passwords("default", master, []string{h.Name})
				if err != nil || p[h.Name] != master {
					t.Fatalf("lost first password: %v", err)
				}
			}
			if b, err := os.ReadFile(history); err != nil || string(b) != "history" || config.CurrentTenant("") != "default" || TenantExists("global") {
				t.Errorf("unexpected change during migration: %v", err)
			}
		})
	}
}
