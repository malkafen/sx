package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestRenameRecovery(t *testing.T) {
	for _, mode := range []string{"deleted", "staged", "unrelated", "empty"} {
		t.Run(mode, func(t *testing.T) {
			setup(t)
			const master = "recovery test value"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "password"}
			next := h
			next.Name = "delta"
			must(AddHost("lab", h))
			if mode != "empty" {
				must(SetPassword("lab", master, h.Name, master))
			}
			orphan := config.Host{Name: next.Name, Host: "192.0.2.2"}
			if mode == "unrelated" {
				orphan.Name = "removed"
			}
			if mode == "staged" {
				d, err := vault.Open(master)
				must(err)
				d.Set("lab", next.Name, master)
				d.Bind("lab", next.Name, h.Host)
				must(vault.Save(master, d))
			} else {
				must(AddHost("lab", orphan))
				must(SetPassword("lab", master, orphan.Name, master+master))
				vault.Forget()
				must(RemoveHost("lab", orphan.Name))
			}
			vault.Forget()
			stored, err := RenamePasswordHost("lab", master, h, next, PasswordReplacement{})
			must(err)
			if stored != (mode != "empty") || hosts(t).Find(next.Name) == nil {
				t.Fatal("unexpected rename result")
			}
			vault.Forget()
			d, err := vault.Open(master)
			must(err)
			if _, exists := d.Get("lab", h.Name); exists {
				t.Error("old entry survived rename")
			}
			if _, exists := d.Get("lab", "removed"); exists {
				t.Error("unrelated orphan survived rename")
			}
			p, has := d.Get("lab", next.Name)
			if has != stored || (has && (p != master || d.Bindings["lab/"+next.Name] != h.Host)) {
				t.Error("incorrect password after retry")
			}
		})
	}
}

func TestRenameInterruptedBinding(t *testing.T) {
	for _, published := range []bool{false, true} {
		setup(t)
		const master = "interruption test value"
		source := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "password"}
		target := source
		target.Name = "delta"
		d := &vault.Data{}
		d.Set("lab", source.Name, master)
		if err := AddHost("lab", source); err != nil {
			t.Fatal(err)
		}
		if copied, err := stageRename(d, "lab", source, target, PasswordReplacement{}); err != nil || !copied {
			t.Fatalf("stage failed: %v", err)
		}
		if err := vault.Save(master, d); err != nil {
			t.Fatal(err)
		}
		vault.Forget()
		live, free := source, target
		if published {
			live, free = target, source
		}
		free.Host = "192.0.2.3"
		if published {
			f := hosts(t)
			if err := f.Replace(source.Name, target); err != nil {
				t.Fatal(err)
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
		}
		if err := AddHost("lab", free); err != nil {
			t.Fatal(err)
		}
		p, err := Passwords("lab", master, []string{live.Name, free.Name})
		if err != nil || len(p) != 1 || p[live.Name] != master {
			t.Errorf("published=%v: incorrect binding after interruption: %v", published, err)
		}
	}
}

func TestRenameBlockedPassword(t *testing.T) {
	setup(t)
	const master = "blocked password test"
	h := config.Host{Name: "alpha", Host: "192.0.2.1", RequireBinding: true}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	if err := update(master, true, func(d *vault.Data) error { d.Set("lab", h.Name, master); return nil }); err != nil {
		t.Fatal(err)
	}
	to := h
	to.Name = "delta"
	if _, err := RenamePasswordHost("lab", master, h, to, PasswordReplacement{}); err == nil {
		t.Fatal("renamed a blocked password without its original address")
	}
	if hosts(t).Find(h.Name) == nil {
		t.Fatal("inventory changed")
	}
}

func TestRenameCleanupWarning(t *testing.T) {
	setup(t)
	const master = "cleanup test value"
	d := &vault.Data{}
	d.Set("lab", "alpha", master)
	if err := os.Mkdir(paths.VaultFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	aliasErr := errors.New("cannot publish aliases")
	err := finishRename(d, "lab", master, "alpha", &Warning{aliasErr})
	if !IsWarning(err) || !errors.Is(err, aliasErr) || strings.Count(err.Error(), "warning:") != 1 || !strings.Contains(err.Error(), "extra password") {
		t.Fatalf("cleanup warning: %v", err)
	}
}
