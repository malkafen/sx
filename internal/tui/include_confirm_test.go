package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/paths"
)

func TestTwoAddIncludeConfirmations(t *testing.T) {
	const original = "Host web\n  HostName 192.0.2.1\n"
	for _, kind := range []string{"regular", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			first := toolsModel(t, original)
			path := paths.UserSSHConfig()
			if kind == "symlink" {
				if err := os.Rename(path, path+".target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("config.target", path); err != nil {
					t.Fatal(err)
				}
			}
			second := New(Options{Tenant: "dev"}).(*model)
			defer second.shutdown()
			for _, m := range []*model{first, second} {
				u := openTools(t, m, "add Include to ~/.ssh/config")
				u.cur = 1
				u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			second.Update(digitKey("y"))
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			first.Update(digitKey("y"))
			checkSingleInclude(t, path, original, before)
			if kind == "symlink" {
				if got, err := os.Readlink(path); err != nil || got != "config.target" {
					t.Fatalf("lost config link: %q, %v", got, err)
				}
			}
		})
	}
}

func checkSingleInclude(t *testing.T, path, original string, before os.FileInfo) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || strings.Count(string(data), app.IncludeLine()) != 1 || !strings.HasSuffix(string(data), original) {
		t.Fatalf("unexpected config: %q, %v", data, err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0600 {
		t.Fatalf("second confirmation changed config: %v, %v", after, err)
	}
	checkIncludeBackup(t, path, original)
}

func checkIncludeBackup(t *testing.T, path, original string) {
	t.Helper()
	backups, err := filepath.Glob(path + ".sx-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups: %v, %v", backups, err)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || string(data) != original {
		t.Fatalf("unexpected backup: %q, %v", data, err)
	}
}
