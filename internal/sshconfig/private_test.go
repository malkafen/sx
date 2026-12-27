package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

const privateUser = "Host other\n  User user\n"
const privateInclude = `  iNcLuDe='my hosts' "~/.config/sx/ssh_config" other # local
Include unrelated # keep
`

func TestExplicitConfigNoMatch(t *testing.T) {
	testHome(t)
	saveTenants(t)
	breakTenant(t)
	writeFile(t, paths.GeneratedSSHConfig(), "stale\n")
	path, remove, err := ExplicitConfig(t.Context(), []string{"lab.unknown", "192.0.2.1", "db"})
	if remove != nil {
		t.Cleanup(remove)
	}
	if path == "" || remove == nil || err != nil {
		t.Fatalf("expected a snapshot: %q, %v", path, err)
	}
	checkFile(t, path, goldenHeader+labConfig)
	checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+labConfig)
}

func TestExplicitConfig(t *testing.T) {
	const aliases = goldenHeader + `
# --- tenant lab ---

Host lab.web
  HostName 192.0.2.1
` + opsConfig
	for _, tc := range []struct {
		address string
		include bool
	}{
		{"web", false},
		{"WeB", true},
	} {
		t.Run(tc.address, func(t *testing.T) {
			preparePrivate(t, tc.include)
			path, remove, err := ExplicitConfig(t.Context(), []string{"other", tc.address})
			if err != nil {
				t.Fatal(err)
			}
			checkPrivate(t, path, remove, aliases, tc.include)
			checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+labConfig+opsConfig)
		})
	}
}

func TestSnapshot(t *testing.T) {
	loaded := &config.HostsFile{Hosts: []config.Host{{Name: "app", Host: "192.0.2.3"}}}
	const aliases = goldenHeader + `
# --- tenant lab ---

Host lab.app app
  HostName 192.0.2.3
` + opsConfig
	for _, tc := range []struct {
		name    string
		include bool
	}{
		{"aliases", false},
		{"include", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			preparePrivate(t, tc.include)
			writeFile(t, paths.GeneratedSSHConfig(), "existing\n")
			path, remove, err := Snapshot("lab", loaded)
			if err != nil {
				t.Fatal(err)
			}
			checkPrivate(t, path, remove, aliases, tc.include)
			checkFile(t, paths.GeneratedSSHConfig(), "existing\n")
		})
	}
}

func preparePrivate(t *testing.T, include bool) {
	t.Helper()
	testHome(t)
	saveTenants(t)
	user := privateUser
	if include {
		user = privateInclude + user
	}
	writeFile(t, paths.UserSSHConfig(), user)
}

func checkPrivateDir(t *testing.T, path string, remove func(), root string) string {
	t.Helper()
	if path == "" || remove == nil {
		t.Fatalf("missing private config: path %q, remove nil: %t", path, remove == nil)
	}
	dir := filepath.Dir(path)
	t.Cleanup(func() {
		remove()
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("private directory after remove: %v", err)
		}
	})
	checkMode(t, dir, os.ModeDir|0o700)
	if filepath.Dir(dir) != root {
		t.Errorf("want private directory under %s, got %q", root, dir)
	}
	return dir
}

func checkPrivate(t *testing.T, path string, remove func(), aliases string, include bool) {
	t.Helper()
	dir := checkPrivateDir(t, path, remove, paths.RuntimeDir())
	generated := filepath.Join(dir, "aliases")
	checkFile(t, generated, aliases)
	if !include {
		if path != generated {
			t.Errorf("got %q, want %q", path, generated)
		}
		checkFile(t, paths.UserSSHConfig(), privateUser)
		return
	}
	if path != filepath.Join(dir, "config") {
		t.Errorf("want config in %q, got %q", dir, path)
	}
	want := `Include "my hosts" ` + generated + " other\nInclude unrelated # keep\n" +
		privateUser + "\nHost *\nInclude \"" + SystemConfig + "\"\n"
	checkFile(t, path, want)
	checkFile(t, paths.UserSSHConfig(), privateInclude+privateUser)
}

func TestPrivateFallback(t *testing.T) {
	testHome(t)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), "odd $dir"))
	path, remove, err := Snapshot("lab", &config.HostsFile{})
	if err != nil {
		t.Fatal(err)
	}
	checkPrivateDir(t, path, remove, "/tmp")
	checkFile(t, path, goldenHeader+"\n# --- tenant lab ---\n")

	saveTenants(t)
	path, remove, err = ExplicitConfig(t.Context(), []string{"web"})
	if err != nil {
		t.Fatal(err)
	}
	checkPrivateDir(t, path, remove, "/tmp")
}

func TestSnapshotBlockedRuntime(t *testing.T) {
	testHome(t)
	writeFile(t, paths.RuntimeDir(), "occupied")
	path, remove, err := Snapshot("lab", &config.HostsFile{})
	if remove != nil {
		t.Cleanup(remove)
	}
	want := "mkdir " + paths.RuntimeDir() + ": not a directory"
	if path != "" || remove != nil || err == nil || err.Error() != want {
		t.Fatalf("got %q, remove nil: %t, %v, want %q", path, remove == nil, err, want)
	}
	checkFile(t, paths.RuntimeDir(), "occupied")
}

func TestExplicitConfigQualifiedName(t *testing.T) {
	testHome(t)
	saveTenants(t)
	path, remove, err := ExplicitConfig(t.Context(), []string{"lab.web"})
	if err != nil {
		t.Fatal(err)
	}
	if remove == nil {
		t.Fatal("missing private configuration")
	}
	defer remove()
	checkFile(t, path, goldenHeader+strings.Replace(labConfig, "Host lab.web web", "Host web", 1)+opsConfig)
	checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+labConfig+opsConfig)
}
