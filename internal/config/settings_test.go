package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func configHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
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

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Errorf("%s = %q, want %q", path, data, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("%s mode = %o, want 0600", path, info.Mode().Perm())
	}
}

func checkMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s should be absent, got %v", path, err)
	}
}

func TestSettings(t *testing.T) {
	for _, tc := range []struct {
		name, data, listen  string
		detach, stats, last bool
	}{
		{"absent", "", "127.0.0.1:0", true, true, false},
		{"empty listen", "share_listen: ''\n", "127.0.0.1:0", true, true, false},
		{"detach", "share_listen: 192.0.2.1:7777\ndetach: false\nstats: true\nclose_to_last: true\n",
			"192.0.2.1:7777", false, true, true},
		{"stats", "detach: true\nstats: false\nclose_to_last: false\n",
			"127.0.0.1:0", true, false, false},
		{"ignored", "save: false\ntenant_save: false\nunknown: [1]\n", "127.0.0.1:0", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			if tc.data != "" {
				writeFile(t, paths.GlobalConfig(), tc.data)
			}
			if got := ShareListen(); got != tc.listen {
				t.Errorf("ShareListen = %q, want %q", got, tc.listen)
			}
			if got := DetachEnabled(); got != tc.detach {
				t.Errorf("DetachEnabled = %v, want %v", got, tc.detach)
			}
			if got := StatsEnabled(); got != tc.stats {
				t.Errorf("StatsEnabled = %v, want %v", got, tc.stats)
			}
			if got := CloseToLast(); got != tc.last {
				t.Errorf("CloseToLast = %v, want %v", got, tc.last)
			}
		})
	}
}

func TestSetCurrentTenant(t *testing.T) {
	configHome(t)
	const settings = `prefix: ctrl+a
detach: false
stats: true
osc52: false
renumber_tabs: true
close_to_last: false
share_listen: 192.0.2.1:7777
restore: maybe
restore_text: [1]
restore_lines: "25"
restore_interval: 1.5
restore_max_mb: {a: 1}
restore_days: 7
`
	path := paths.GlobalConfig()
	writeFile(t, path, "current: old\nsave: true\ntenant_save: false\nunknown: [1]\n"+settings)
	if err := SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, path, "current: lab\n"+settings)
}

func TestSetCurrentTenantBroken(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"syntax", "current: [\n", "yaml: line 1: did not find expected node content"},
		{"type", "current: lab\nstats: []\n", "yaml: unmarshal errors:\n  line 2: cannot unmarshal !!seq into bool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			path := paths.GlobalConfig()
			writeFile(t, path, tc.data)
			checkError(t, SetCurrentTenant("web"), path+": "+tc.want)
			checkFile(t, path, tc.data)
		})
	}
}

func TestSetCurrentTenantDanglingLink(t *testing.T) {
	configHome(t)
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := paths.GlobalConfig()
	if err := os.Symlink("missing.yaml", path); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("web"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("SetCurrentTenant = %v, want file not found", err)
	}
	if target, err := os.Readlink(path); err != nil || target != "missing.yaml" {
		t.Errorf("link = %q, %v", target, err)
	}
}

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

func TestRecordedTenant(t *testing.T) {
	full := strings.Repeat("a", 32)
	const warning = "yaml: unmarshal errors:\n  line 2: cannot unmarshal !!seq into bool"
	for _, tc := range []struct{ name, data, tenant, message string }{
		{"absent", "", "global", ""},
		{"no current", "detach: false\n", "global", ""},
		{"explicit", "current: lab\n", "lab", ""},
		{"limit", "current: " + full + "\n", full, ""},
		{"null", "current: null\n", "", "current cannot be null"},
		{"type", "current: [lab]\n", "", "current: line 1: cannot unmarshal !!seq into string"},
		{"invalid", "current: Bad\n", "", `invalid current tenant "Bad"`},
		{"invalid before warning", "stats: []\ncurrent: Bad\n", "", `invalid current tenant "Bad"`},
		{"long", "current: " + full + "a\n", "", "current exceeds 32 bytes"},
		{"bytes", "current: " + strings.Repeat("é", 17) + "\n", "", "current exceeds 32 bytes"},
		{"broken", "current: [\n", "", "yaml: line 1: did not find expected node content"},
		{"warning", "current: lab\nstats: []\n", "lab", warning},
		{"default warning", "unknown: 1\nstats: []\n", "global", warning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			path := paths.GlobalConfig()
			if tc.data != "" {
				writeFile(t, path, tc.data)
			}
			got, err := RecordedTenant()
			if tc.message != "" {
				checkError(t, err, path+": "+tc.message)
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tc.tenant {
				t.Errorf("RecordedTenant = %q, want %q", got, tc.tenant)
			}
		})
	}
}

func TestSetCurrentTenantWithAlias(t *testing.T) {
	configHome(t)
	for _, data := range []string{
		"stats: &a false\nrestore_lines: [*a]\n",
		"settings: &a [false]\nrestore_lines: {item: *a}\n",
		"stats: &a false\nrestore: *a\n",
		"stats: &a false\nrestore_lines: {<<: *a}\n",
		"restore_lines: &a [*a]\n",
		"stats: &a false\nrestore_lines: [*a, *a]\n",
	} {
		writeFile(t, paths.GlobalConfig(), data)
		before := RestoreSettings()
		if err := SetCurrentTenant("lab"); err != nil {
			t.Fatalf("save %q: %v", data, err)
		}
		if got, err := RecordedTenant(); got != "lab" || err != nil {
			t.Errorf("read %q after save: got %q, %v", data, got, err)
		}
		if got := RestoreSettings(); got != before {
			t.Errorf("restore settings for %q changed from %+v to %+v", data, before, got)
		}
	}
}

func TestMigrateDefaultWithRecursiveAlias(t *testing.T) {
	configHome(t)
	writeFile(t, paths.HostsFile("default"), "hosts: []\n")
	writeFile(t, paths.GlobalConfig(), "current: default\nrestore_lines: &a [*a]\n")
	if moved, err := MigrateDefault(); !moved || err != nil {
		t.Fatalf("migrate: %v, %v", moved, err)
	}
	checkFile(t, paths.GlobalConfig(), "current: global\nrestore_lines: &a [*a]\n")
	if got, err := RecordedTenant(); got != "global" || err != nil {
		t.Fatalf("got %q, %v", got, err)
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
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("tenant dir mode = %v, %v; want 0700", st.Mode().Perm(), err)
	}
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
}
