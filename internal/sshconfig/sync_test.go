package sshconfig

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func testHome(t *testing.T) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	old := SystemConfig
	SystemConfig = filepath.Join(home, "system config")
	t.Cleanup(func() { SystemConfig = old })
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkMode(t *testing.T, path string, want os.FileMode) os.FileInfo {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode() != want {
		t.Errorf("%s: mode %v, want %v", path, st.Mode(), want)
	}
	return st
}

func checkFile(t *testing.T, path, want string) os.FileInfo {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s: got %q, want %q", path, got, want)
	}
	return checkMode(t, path, 0o600)
}

const labConfig = `
# --- tenant lab ---

Host lab.web web
  HostName 192.0.2.1
`

const opsConfig = `
# --- tenant ops ---

Host ops.db db
  HostName 192.0.2.2
`

func saveTenants(t *testing.T) {
	t.Helper()
	writeFile(t, paths.HostsFile("lab"), "hosts:\n  - name: web\n    host: 192.0.2.1\n")
	writeFile(t, paths.HostsFile("ops"), "hosts:\n  - name: db\n    host: 192.0.2.2\n")
}

func breakTenant(t *testing.T) string {
	t.Helper()
	path := paths.HostsFile("ops")
	writeFile(t, path, "version: 99\n")
	return path + ": unsupported version 99"
}

func syncExcept(t *testing.T, except string) error {
	return syncHosts(t.Context(), map[string]*config.HostsFile{}, except)
}

func TestSyncWrites(t *testing.T) {
	testHome(t)
	saveTenants(t)
	path := paths.GeneratedSSHConfig()
	const want = goldenHeader + labConfig + opsConfig
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	past := time.Unix(1_000_000_000, 0)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	before := checkFile(t, path, want)
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	after := checkFile(t, path, want)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Error("Sync rewrote unchanged config")
	}
	if err := Regenerate(); err != nil {
		t.Fatal(err)
	}
	if os.SameFile(after, checkFile(t, path, want)) {
		t.Error("Regenerate did not replace unchanged config")
	}
	if err := syncExcept(t, "lab"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, path, goldenHeader+opsConfig)
}

func TestBrokenTenants(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"Sync", Sync},
		{"Regenerate", Regenerate},
		{"excluded tenant", func() error { return syncExcept(t, "absent") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			saveTenants(t)
			want := "ssh_config generated without broken tenants: [tenant ops: " + breakTenant(t) + "]"
			path := paths.GeneratedSSHConfig()
			writeFile(t, path, goldenHeader+labConfig+opsConfig)
			if err := tc.run(); !errors.Is(err, ErrBrokenTenants) || err.Error() != want {
				t.Errorf("got %v, want ErrBrokenTenants with %q", err, want)
			}
			checkFile(t, path, goldenHeader+labConfig)
		})
	}
	testHome(t)
	saveTenants(t)
	breakTenant(t)
	if err := syncExcept(t, "ops"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+labConfig)
}

func TestSyncTenant(t *testing.T) {
	lab := &config.HostsFile{Version: 1, Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}
	empty := &config.HostsFile{Version: 1}
	for _, tc := range []struct {
		name, tenant string
		broken       bool
		want         *config.HostsFile
		aliases      string
	}{
		{"healthy", "lab", false, lab, labConfig + opsConfig},
		{"broken-other", "lab", true, lab, labConfig},
		{"broken-selected", "ops", true, nil, labConfig},
		{"absent", "absent", false, empty, labConfig + opsConfig},
		{"empty", "empty", false, empty, "\n# --- tenant empty ---\n" + labConfig + opsConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			saveTenants(t)
			var loadErr string
			if tc.broken {
				loadErr = breakTenant(t)
			}
			if tc.tenant == "empty" {
				if err := os.Mkdir(paths.TenantDir("empty"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			got, err := SyncTenant(t.Context(), tc.tenant)
			if tc.want == nil {
				if err == nil || err.Error() != loadErr {
					t.Errorf("got %v, want %q", err, loadErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+tc.aliases)
			if config.TenantExists("absent") {
				t.Error("created absent tenant")
			}
		})
	}
}

func TestSyncErrorOrder(t *testing.T) {
	testHome(t)
	saveTenants(t)
	loadErr := breakTenant(t)
	path := paths.GeneratedSSHConfig()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, run := range []func() error{Regenerate, Sync} {
		if err := run(); !errors.Is(err, os.ErrExist) {
			t.Errorf("got %v, want write error before ErrBrokenTenants", err)
		}
	}
	if f, err := SyncTenant(t.Context(), "lab"); f != nil || !errors.Is(err, os.ErrExist) {
		t.Errorf("SyncTenant(lab) = %+v, %v, want nil and write error", f, err)
	}
	if f, err := SyncTenant(t.Context(), "ops"); f != nil || err == nil || err.Error() != loadErr {
		t.Errorf("SyncTenant(ops) = %+v, %v, want nil and %q", f, err, loadErr)
	}
	p, remove, err := ExplicitConfig(t.Context(), []string{"absent"})
	if p != "" || remove != nil || !errors.Is(err, os.ErrExist) {
		t.Errorf("ExplicitConfig = %q, remove nil: %t, %v, want write error before alias check", p, remove == nil, err)
	}
}

func TestSyncLinkedTenant(t *testing.T) {
	testHome(t)
	writeFile(t, paths.HostsFile("ops"), "hosts: []\n")
	linked := filepath.Join(paths.Home(), "linked")
	writeFile(t, filepath.Join(linked, "hosts.yaml"), "hosts: [{name: web, host: 192.0.2.1}]\n")
	for name, target := range map[string]string{"lab": linked, "file": filepath.Join(linked, "hosts.yaml"), "missing": "absent"} {
		if err := os.Symlink(target, paths.TenantDir(name)); err != nil {
			t.Fatal(err)
		}
	}
	if got := config.Tenants(); !reflect.DeepEqual(got, []string{"lab", "ops"}) {
		t.Errorf("Tenants = %v", got)
	}
	for _, tenant := range []string{"lab", "ops", "lab"} {
		if _, err := SyncTenant(t.Context(), tenant); err != nil {
			t.Fatal(err)
		}
		checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+labConfig+"\n# --- tenant ops ---\n")
	}
}
