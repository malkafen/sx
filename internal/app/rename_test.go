package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestRenamePasswordHost(t *testing.T) {
	for _, mode := range []string{"replace", "old address", "inventory full", "vault full", "destination conflict", "alias warning"} {
		t.Run(mode, func(t *testing.T) {
			if strings.HasSuffix(mode, "full") && os.Getenv("SX_TEST_RENAME_LIMIT") == "" {
				runRenameLimit(t)
				return
			}
			setup(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			const master = "synthetic master"
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "password"}
			must(AddHost("lab", h))
			must(history.Append("lab", history.Record{Host: h.Name, Op: "ssh"}))
			must(SetPassword("lab", master, h.Name, "first"))
			next := h
			next.Name = "delta"
			replacement := ""
			switch mode {
			case "replace":
				next.Host = "192.0.2.2"
				replacement = "second"
			case "old address":
				next.Host = "192.0.2.2"
			case "inventory full", "vault full":
				next.Note = strings.Repeat("n", 1024)
			case "destination conflict":
				must(AddHost("lab", next))
				d, err := vault.Open(master)
				must(err)
				d.Set("lab", next.Name, "other")
				must(vault.Save(master, d))
			case "alias warning":
				must(os.Remove(paths.GeneratedSSHConfig()))
				must(os.Mkdir(paths.GeneratedSSHConfig(), 0700))
			}
			var stored bool
			var err error
			func() {
				if strings.HasSuffix(mode, "full") {
					var old unix.Rlimit
					must(unix.Getrlimit(unix.RLIMIT_FSIZE, &old))
					limit := old
					limit.Cur = 512
					if mode == "vault full" {
						limit.Cur = 1
					}
					must(unix.Setrlimit(unix.RLIMIT_FSIZE, &limit))
					defer func() { must(unix.Setrlimit(unix.RLIMIT_FSIZE, &old)) }()
				}
				stored, err = RenamePasswordHost("lab", master, h, next, PasswordReplacement{Value: replacement, Address: Addr(&next)})
			}()
			success := mode == "replace" || mode == "old address" || mode == "alias warning"
			if stored != success || ok(err) != success || IsWarning(err) != (mode == "alias warning") {
				t.Fatalf("unexpected rename result: %v, %v", stored, err)
			}
			vault.Forget()
			d, err := vault.Open(master)
			must(err)
			name, other := h.Name, next.Name
			if success {
				name, other = other, name
			}
			expected, addr := "first", h.Host
			if mode == "replace" {
				expected, addr = replacement, next.Host
			}
			if hosts(t).Find(name) == nil || (hosts(t).Find(other) != nil) != (mode == "destination conflict") || history.Read("lab")[0].Host != name {
				t.Error("inventory and history disagree")
			}
			if d.Tenants["lab"][name] != expected || d.Bindings["lab/"+name] != addr {
				t.Error("lost password or binding")
			}
			if mode == "destination conflict" {
				if d.Tenants["lab"][other] != "other" {
					t.Error("overwrote destination password")
				}
			} else if _, exists := d.Get("lab", other); exists {
				t.Error("unused password left behind")
			}
			pw, err := Passwords("lab", master, []string{name})
			must(err)
			if mode == "old address" && len(pw) != 0 {
				t.Error("old password reached a new address")
			}
		})
	}
}

func TestRenameKeyWithLegacyPassword(t *testing.T) {
	setup(t)
	const master = "legacy rename test"
	h := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "key"}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	if err := update(master, true, func(d *vault.Data) error {
		d.Set("lab", h.Name, master)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changed := h
	changed.Name = "delta"
	changed.Host = "192.0.2.2"
	if err := UpdateHost("lab", h, changed); err == nil {
		t.Fatal("renamed without checking stored passwords")
	}
	if stored, err := RenamePasswordHost("lab", master, h, changed, PasswordReplacement{}); !stored || err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	vault.Forget()
	if has, err := HasPassword("lab", master, changed.Name); err != nil || !has {
		t.Fatalf("lost password: %v", err)
	}
	if pw, err := Passwords("lab", master, []string{changed.Name}); err != nil || len(pw) != 0 {
		t.Fatalf("password available for a different address: %v", err)
	}
}

// An in-process file limit also applies to the Go test cache log.
func runRenameLimit(t *testing.T) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$", "-test.v")
	cmd.Env = append(os.Environ(), "SX_TEST_RENAME_LIMIT=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()+" (") {
		t.Fatalf("file limit test failed: %v\n%s", err, out)
	}
}
