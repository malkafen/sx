package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/paths"
)

func TestSetCurrentTenantKeepsLink(t *testing.T) {
	configHome(t)
	dir := t.TempDir()
	settings := filepath.Join(dir, "config.yaml")
	writeFile(t, settings, "current: global\ndetach: false\n")
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	link := paths.GlobalConfig()
	if err := os.Symlink(settings, link); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(link); err != nil || target != settings {
		t.Errorf("config link = %q, %v; want %q", target, err, settings)
	}
	checkFile(t, settings, "current: lab\ndetach: false\n")

	inventory := filepath.Join(dir, "hosts.yaml")
	writeFile(t, inventory, "version: 1\nhosts: []\n")
	if err := os.MkdirAll(paths.TenantDir("lab"), 0o700); err != nil {
		t.Fatal(err)
	}
	hosts := paths.HostsFile("lab")
	if err := os.Symlink(inventory, hosts); err != nil {
		t.Fatal(err)
	}
	f := &HostsFile{Version: 1, Hosts: []Host{{Name: "delta", Host: "192.0.2.1"}}}
	if err := SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(hosts); err != nil || target != inventory {
		t.Errorf("hosts link = %q, %v; want %q", target, err, inventory)
	}
	if data, err := os.ReadFile(inventory); err != nil || !strings.Contains(string(data), "name: delta") {
		t.Errorf("inventory = %q, %v; want host delta", data, err)
	}
}

func TestSaveKeepsTenantDirMode(t *testing.T) {
	configHome(t)
	dir := filepath.Dir(paths.HostsFile("lab"))
	writeFile(t, paths.HostsFile("lab"), "version: 1\nhosts: []\n")
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveHosts("lab", &HostsFile{Version: 1}); err != nil {
		t.Fatal(err)
	}
	checkDirMode(t, dir, 0o700)
}

func TestSetCurrentTenantSameKeepsLinkedComment(t *testing.T) {
	configHome(t)
	dir := t.TempDir()
	settings := filepath.Join(dir, "config.yaml")
	const data = "# my notes\ncurrent: lab\nunknown: [1]\n"
	writeFile(t, settings, data)
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(settings, paths.GlobalConfig()); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, settings, data)
	if _, err := os.Readlink(paths.GlobalConfig()); err != nil {
		t.Fatal(err)
	}
}

func checkDirMode(t *testing.T, dir string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != want {
		t.Errorf("%s mode = %o, want %o", dir, got, want)
	}
}

func TestSaveHostsRelativeLink(t *testing.T) {
	configHome(t)
	dir := paths.TenantDir("lab")
	shared := t.TempDir()
	path := filepath.Join(shared, "inventory")
	writeFile(t, path, "hosts: []\n")
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	link := paths.HostsFile("lab")
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := SaveHosts("lab", &HostsFile{Hosts: []Host{{Name: "delta", Host: "example.com"}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != rel {
		t.Errorf("link = %q, %v; want %q", got, err, rel)
	}
	prev, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(prev, st) || st.Mode().Perm() != 0o600 {
		t.Errorf("expected atomic replacement with mode 0600, got %v", st)
	}
	checkDirMode(t, shared, 0o755)
}

func TestSaveHostsInvalidLink(t *testing.T) {
	for _, dest := range []string{"missing", "hosts.yaml", "fifo"} {
		t.Run(dest, func(t *testing.T) {
			configHome(t)
			dir := paths.TenantDir("lab")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if dest == "fifo" {
				if err := unix.Mkfifo(filepath.Join(dir, dest), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			link := paths.HostsFile("lab")
			if err := os.Symlink(dest, link); err != nil {
				t.Fatal(err)
			}
			if dest == "fifo" {
				if err := os.Symlink(link, paths.GlobalConfig()); err != nil {
					t.Fatal(err)
				}
				if err := SetCurrentTenant("web"); err == nil {
					t.Error("saved settings through FIFO")
				}
			}
			if _, err := LoadHosts("lab"); err == nil {
				t.Error("load succeeded")
			}
			if err := SaveHosts("lab", &HostsFile{}); err == nil {
				t.Error("save succeeded")
			}
			if got, err := os.Readlink(link); err != nil || got != dest {
				t.Errorf("link = %q, %v; want %q", got, err, dest)
			}
		})
	}
}

func TestImplicitGlobalKeepsLinkedSettings(t *testing.T) {
	configHome(t)
	settings := filepath.Join(t.TempDir(), "settings")
	const data = "# shared\ndetach: false\n"
	writeFile(t, settings, data)
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(settings, paths.GlobalConfig()); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant(DefaultTenant); err != nil {
		t.Fatal(err)
	}
	checkFile(t, settings, data)
	if _, err := os.Readlink(paths.GlobalConfig()); err != nil {
		t.Fatal(err)
	}
}

func TestSaveInLinkedTenantDirectory(t *testing.T) {
	configHome(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.TenantsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, paths.TenantDir("lab")); err != nil {
		t.Fatal(err)
	}
	if err := CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkDirMode(t, dir, 0o755)
	if err := SaveHosts("lab", &HostsFile{}); err != nil {
		t.Fatal(err)
	}
	checkDirMode(t, dir, 0o755)
	if err := os.Rename(paths.HostsFile("lab"), filepath.Join(dir, "inventory")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inventory", paths.HostsFile("lab")); err != nil {
		t.Fatal(err)
	}
	if err := SaveHosts("lab", &HostsFile{}); err != nil {
		t.Fatal(err)
	}
	checkDirMode(t, dir, 0o755)
}
