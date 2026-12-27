package app

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func TestRenameDuringTenantRemoval(t *testing.T) {
	for _, order := range []string{"remove first", "rename first"} {
		t.Run(order, func(t *testing.T) {
			setup(t)
			const master = "tenant removal test"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Auth: "password"}
			must(AddHost("lab", h))
			must(SetPassword("lab", master, h.Name, master))
			must(history.Append("lab", history.Record{Host: h.Name, Op: "ssh"}))
			next := h
			next.Name = "delta"
			rename := func() error {
				_, err := RenamePasswordHost("lab", master, h, next, PasswordReplacement{})
				return err
			}
			if order == "remove first" {
				must(RemoveTenant("lab"))
				if err := rename(); err == nil {
					t.Error("renamed a deleted tenant")
				}
			} else {
				before, err := os.Stat(paths.VaultFile())
				must(err)
				dir, err := inventoryLock("lab", unix.LOCK_EX)
				must(err)
				defer dir.Close()
				renamed, removed := make(chan error, 1), make(chan error, 1)
				go func() { renamed <- rename() }()
				waitForStagedVault(t, before, renamed)
				go func() { removed <- RemoveTenant("lab") }()
				select {
				case err := <-removed:
					dir.Close()
					<-renamed
					t.Fatalf("tenant removal bypassed a staged rename: %v", err)
				case <-time.After(200 * time.Millisecond):
				}
				must(dir.Close())
				must(<-renamed)
				must(<-removed)
			}
			for _, dir := range []string{paths.TenantDir("lab"), paths.TenantState("lab")} {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Errorf("tenant path recreated: %v", err)
				}
			}
		})
	}
}

func waitForStagedVault(t *testing.T, before os.FileInfo, renamed <-chan error) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-renamed:
			t.Fatalf("rename ended before publication: %v", err)
		case <-timeout.C:
			t.Fatal("vault was not staged")
		case <-poll.C:
			if now, err := os.Stat(paths.VaultFile()); err == nil && !os.SameFile(before, now) {
				return
			}
		}
	}
}
