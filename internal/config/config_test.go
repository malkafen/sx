package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/paths"
)

func TestNumericAlias(t *testing.T) {
	for _, tc := range []struct{ tenant, name, want string }{
		{"10", "0.2.11", "_10.0.2.11"},
		{"10", "2.11", "_10.2.11"},
		{"10", "523", "_10.523"},
		{"10", "001.002.003", "_10.001.002.003"},
		{"10", "999.1.2.3", "_10.999.1.2.3"},
		{"0xa", "0.2.11", "_0xa.0.2.11"},
		{"10", "0X20B", "_10.0X20B"},
		{"10", "0x1000000", "10.0x1000000"},
		{"10", "0x1.web", "10.0x1.web"},
		{"10", "gate", "10.gate"},
		{"lab", "0.2.11", "lab.0.2.11"},
	} {
		if got := Alias(tc.tenant, tc.name); got != tc.want {
			t.Errorf("Alias(%q, %q) = %q, want %q", tc.tenant, tc.name, got, tc.want)
		}
	}
}

func TestHostValidate(t *testing.T) {
	ok := Host{Name: "web1", Host: "10.0.0.1", User: "deploy", Options: map[string]string{"ServerAliveInterval": "30"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Host{
		{Name: ".x", Host: "h"},
		{Name: "a", Host: "-oProxyCommand=x"},
		{Name: "a", Host: "h h"},
		{Name: "a", Host: "h", User: "-l"},
		{Name: "a", Host: "h", Options: map[string]string{"ProxyCommand": "nc %h %p"}},
		{Name: "a", Host: "h", Options: map[string]string{"LocalCommand": "id"}},
		{Name: "a", Host: "h", Options: map[string]string{"serveraliveinterval": "1"}},
		{Name: "a", Host: "h", Note: "x\ny"},
		{Name: "a", Host: "h", Auth: "agent"},
	}
	for _, h := range bad {
		if h.Validate() == nil {
			t.Errorf("expected error for %+v", h)
		}
	}
}

func TestOSC52Enabled(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if !OSC52Enabled() {
		t.Fatal("OSC 52 should be enabled by default")
	}
	if err := os.MkdirAll(filepath.Dir(paths.GlobalConfig()), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		want  bool
	}{{"false", false}, {"true", true}} {
		if err := os.WriteFile(paths.GlobalConfig(), []byte("osc52: "+tc.value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SetCurrentTenant("lab"); err != nil {
			t.Fatal(err)
		}
		if got := OSC52Enabled(); got != tc.want {
			t.Fatalf("osc52: %s: got %v", tc.value, got)
		}
	}
}

func TestRenumberTabs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if RenumberTabs() {
		t.Fatal("renumber_tabs should be off by default")
	}
	if err := SetCurrentTenant("lab"); err != nil { // creates config.yaml
		t.Fatal(err)
	}
	if CloseToLast() {
		t.Fatal("close_to_last should be off by default")
	}
	if err := os.WriteFile(paths.GlobalConfig(), []byte("renumber_tabs: true\nclose_to_last: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("lab"); err != nil || !RenumberTabs() || !CloseToLast() {
		t.Fatalf("renumber_tabs, close_to_last: true not kept: %v", err)
	}
}

func TestRestoreSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	def := Restore{Layout: true, Lines: 100, Interval: 30 * time.Minute, MaxBytes: 10 << 20, MaxAge: 30 * 24 * time.Hour}
	if got := RestoreSettings(); got != def {
		t.Fatalf("defaults: got %+v", got)
	}
	if err := os.MkdirAll(filepath.Dir(paths.GlobalConfig()), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		yaml string
		want func(r *Restore)
	}{
		{"restore: false\nrestore_text: true\n", func(r *Restore) { r.Layout, r.Text = false, true }},
		{"restore_lines: 0\nrestore_text: true\n", func(r *Restore) { r.Text = true }},
		{"restore_lines: 20\n", func(r *Restore) { r.Lines = 20 }},
		{"restore_lines: 99999\n", func(r *Restore) { r.Lines = 1000 }},
		{"restore_lines: -3\nrestore_days: -1\nrestore_max_mb: -5\nrestore_interval: -1\n", func(r *Restore) {}},
		{"restore_interval: 0\n", func(r *Restore) { r.Interval = 0 }},
		{"restore_interval: 5\nrestore_max_mb: 2\nrestore_days: 7\n", func(r *Restore) {
			r.Interval, r.MaxBytes, r.MaxAge = 5*time.Minute, 2<<20, 7*24*time.Hour
		}},
		// Wrong types fall back to the default, one key at a time.
		{"restore_interval: invalid\nrestore_days: 1.5\nrestore_lines: 20\nrestore_text: true\n", func(r *Restore) {
			r.Lines, r.Text = 20, true
		}},
		{"restore: maybe\nrestore_text: [1]\nrestore_max_mb: {a: 1}\nrestore_lines: 99999999999999999999\nrestore_days: 2\n", func(r *Restore) {
			r.MaxAge = 2 * 24 * time.Hour
		}},
		{"restore_interval:\nrestore_days: ~\nrestore_max_mb: \"5\"\nrestore_lines: 2.0\n", func(r *Restore) {}},
		// Too large values are cut to the maximum before multiplying.
		{"restore_days: 9223372036854775807\nrestore_interval: 9223372036854775807\nrestore_max_mb: 9223372036854775807\n", func(r *Restore) {
			r.MaxAge, r.Interval, r.MaxBytes = 3650*24*time.Hour, 10080*time.Minute, 10240<<20
		}},
		{"restore_days: 3651\nrestore_interval: 10081\nrestore_max_mb: 10241\n", func(r *Restore) {
			r.MaxAge, r.Interval, r.MaxBytes = 3650*24*time.Hour, 10080*time.Minute, 10240<<20
		}},
		{"restore_days: 3650\nrestore_interval: 10080\nrestore_max_mb: 10240\n", func(r *Restore) {
			r.MaxAge, r.Interval, r.MaxBytes = 3650*24*time.Hour, 10080*time.Minute, 10240<<20
		}},
	} {
		if err := os.WriteFile(paths.GlobalConfig(), []byte(tc.yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		want := def
		tc.want(&want)
		if got := RestoreSettings(); got != want {
			t.Errorf("%q: got %+v, want %+v", tc.yaml, got, want)
		}
	}
	// A wrong type does not break the other keys of config.yaml, and
	// SetCurrentTenant keeps all restore keys, the ill-typed one included.
	yml := "osc52: false\nrestore_interval: invalid\nrestore_days: 7\n"
	if err := os.WriteFile(paths.GlobalConfig(), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	if OSC52Enabled() {
		t.Fatal("osc52 lost next to an ill-typed restore key")
	}
	if err := SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if got := RestoreSettings(); got.MaxAge != 7*24*time.Hour || got.Interval != 30*time.Minute {
		t.Fatalf("restore keys changed on write: %+v", got)
	}
	b, _ := os.ReadFile(paths.GlobalConfig())
	if !strings.Contains(string(b), "restore_interval: invalid") || OSC52Enabled() || loadGlobal().Current != "lab" {
		t.Fatalf("config after write:\n%s", b)
	}
}

// TestBrokenGlobalKept: a config.yaml that does not parse is reported and
// never written over.
func TestBrokenGlobalKept(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := SetCurrentTenant("lab"); err != nil { // no config.yaml yet
		t.Fatal(err)
	}
	yml := "prefix: ctrl+a\nosc52: [false\n"
	if err := os.WriteFile(paths.GlobalConfig(), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("web"); err == nil {
		t.Fatal("SetCurrentTenant wrote over a broken config.yaml")
	}
	if b, _ := os.ReadFile(paths.GlobalConfig()); string(b) != yml {
		t.Fatalf("config.yaml changed:\n%s", b)
	}
	if p, err := LoadPrefix(); err == nil || p.Key != DefaultPrefix {
		t.Fatalf("LoadPrefix: %v %v", p, err)
	}
}

func TestChain(t *testing.T) {
	f := &HostsFile{Hosts: []Host{{Name: "a", Host: "h", Jump: "b"}, {Name: "b", Host: "h", Jump: "c"}, {Name: "c", Host: "h"}}}
	ch, err := f.Chain("a")
	if err != nil || len(ch) != 3 || ch[2].Name != "c" {
		t.Fatalf("chain %v %v", ch, err)
	}
	f.Hosts[2].Jump = "a"
	if _, err := f.Chain("a"); err == nil {
		t.Fatal("loop not detected")
	}
}

func TestParseAddress(t *testing.T) {
	cases := map[string][3]any{
		"h":                   {"", "h", 0},
		"u@h:2222":            {"u", "h", 2222},
		"h:1":                 {"", "h", 1},
		"h:65535":             {"", "h", 65535},
		"[2001:db8::1]":       {"", "2001:db8::1", 0},
		"[2001:db8::1]:1":     {"", "2001:db8::1", 1},
		"[2001:db8::1]:65535": {"", "2001:db8::1", 65535},
		"[fe80::1]:22":        {"", "fe80::1", 22},
		"root@example.com":    {"root", "example.com", 0},
	}
	for in, w := range cases {
		addr, err := ParseAddress(in)
		if err != nil || addr.User != w[0] || addr.Host != w[1] || addr.Port != w[2] {
			t.Errorf("%s -> %q %q %d %v", in, addr.User, addr.Host, addr.Port, err)
		}
	}
	for _, in := range []string{
		"h:0", "u@h:0", "h:65536", "[2001:db8::1]:0", "[2001:db8::1]:65536",
		"", "u@h:99999", "u@h:x", "[2001:db8::1]suffix", "user@[2001:db8::1]suffix", "[2001:db8::1]:"} {
		if _, err := ParseAddress(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
	for in, want := range map[string]string{"@host": "empty user", "user@@host": "invalid user"} {
		if _, err := ParseAddress(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want %q", in, err, want)
		}
	}
}

func TestCurrentTenantAndMigrate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if CurrentTenant("") != DefaultTenant || DefaultTenant != "global" {
		t.Fatal("first start must use global")
	}
	if CurrentTenant("lab") != "lab" {
		t.Fatal("flag must win")
	}
	if err := CreateTenant("default"); err != nil {
		t.Fatal(err)
	}
	if err := SaveHosts("default", &HostsFile{Hosts: []Host{{Name: "a", Host: "h"}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.TenantState("default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetCurrentTenant("default"); err != nil {
		t.Fatal(err)
	}
	moved, err := MigrateDefault()
	if err != nil || !moved {
		t.Fatalf("migrate: %v %v", moved, err)
	}
	if TenantExists("default") || !TenantExists("global") {
		t.Fatal("tenant dir not renamed")
	}
	if _, err := os.Stat(paths.TenantState("global")); err != nil {
		t.Fatal("state dir not renamed")
	}
	if f, err := LoadHosts("global"); err != nil || f.Find("a") == nil {
		t.Fatalf("hosts lost: %v", err)
	}
	if CurrentTenant("") != "global" {
		t.Fatal("current not updated")
	}
	if moved, _ := MigrateDefault(); moved {
		t.Fatal("second migration must be a no-op")
	}
	// a "default" created later is an ordinary tenant
	if err := CreateTenant("default"); err != nil {
		t.Fatal(err)
	}
	if moved, _ := MigrateDefault(); moved || !TenantExists("default") {
		t.Fatal("default must stay when global exists")
	}
	if err := SetCurrentTenant("gone"); err != nil {
		t.Fatal(err)
	}
	if CurrentTenant("") != "global" {
		t.Fatal("missing last tenant must fall back to global")
	}
}

func TestReplace(t *testing.T) {
	f := &HostsFile{Hosts: []Host{{Name: "b", Host: "h"}, {Name: "a", Host: "h", Jump: "b"}}}
	if err := f.Replace("b", Host{Name: "bastion", Host: "h2"}); err != nil {
		t.Fatal(err)
	}
	if f.Find("b") != nil || f.Find("bastion").Host != "h2" || f.Find("a").Jump != "bastion" {
		t.Fatalf("%+v", f.Hosts)
	}
	if f.Replace("a", Host{Name: "bastion", Host: "h"}) == nil {
		t.Fatal("rename onto an existing host accepted")
	}
	if f.Replace("zz", Host{Name: "zz", Host: "h"}) == nil {
		t.Fatal("missing host accepted")
	}
}

func TestHasAddressAndFreeName(t *testing.T) {
	f := &HostsFile{Hosts: []Host{{Name: "10.0.0.1", Host: "10.0.0.1", User: "root"}, {Name: "w", Host: "w.lan", Port: 22}}}
	if !f.Hosts[0].HasAddress("root", "10.0.0.1", 22) || f.Hosts[0].HasAddress("", "10.0.0.1", 0) {
		t.Fatal("user/port matching")
	}
	if !f.Hosts[1].HasAddress("", "W.LAN", 0) {
		t.Fatal("port 0 must equal 22, host case-insensitive")
	}
	for base, want := range map[string]string{"10.0.0.1": "10.0.0.1-2", "fe80::1": "fe80-1", "ls": "ls", "": "host"} {
		if got := f.FreeName(base); got != want {
			t.Errorf("FreeName(%q) = %q, want %q", base, got, want)
		}
	}
}

func TestParsePrefix(t *testing.T) {
	for in, want := range map[string]Prefix{
		"ctrl+b": {"ctrl+b", 0x02}, "C-a": {"ctrl+a", 0x01}, "^\\": {"ctrl+\\", 0x1c},
		" Ctrl-] ": {"ctrl+]", 0x1d}, "ctrl+space": {"ctrl+@", 0x00},
	} {
		if p, err := ParsePrefix(in); err != nil || p != want {
			t.Errorf("%q: %+v %v", in, p, err)
		}
	}
	for _, in := range []string{"", "b", "ctrl+", "ctrl+m", "ctrl+i", "ctrl+bb", "alt+b", "ctrl+1"} {
		if _, err := ParsePrefix(in); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
	if p, _ := ParsePrefix("^\\"); p.Label() != "^\\" {
		t.Errorf("label %q", p.Label())
	}
}

func TestLoadPrefix(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if p, err := LoadPrefix(); err != nil || p.Key != DefaultPrefix {
		t.Fatalf("default: %+v %v", p, err)
	}
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.GlobalConfig(), []byte("prefix: C-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadPrefix(); err != nil || p.Key != "ctrl+a" {
		t.Fatalf("set: %+v %v", p, err)
	}
	if err := SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadPrefix(); p.Key != "ctrl+a" {
		t.Fatal("SetCurrentTenant dropped the prefix")
	}
	_ = os.WriteFile(paths.GlobalConfig(), []byte("prefix: x\n"), 0o600)
	if p, err := LoadPrefix(); err == nil || p.Key != DefaultPrefix {
		t.Fatalf("invalid: %+v %v", p, err)
	}
}

// TestExamples: the files in docs parse with known keys only, validate and
// state the defaults.
func TestExamples(t *testing.T) {
	b, err := os.ReadFile("../../docs/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var g global
	if err := dec.Decode(&g); err != nil {
		t.Fatalf("config.example.yaml: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	def := RestoreSettings()
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.GlobalConfig(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := LoadPrefix(); err != nil || p.Key != DefaultPrefix {
		t.Fatalf("prefix: %+v %v", p, err)
	}
	if !DetachEnabled() || !StatsEnabled() || !OSC52Enabled() || RestoreSettings() != def {
		t.Fatalf("not the defaults: %+v", RestoreSettings())
	}

	b, err = os.ReadFile("../../docs/hosts.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dec = yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var f HostsFile
	if err := dec.Decode(&f); err != nil {
		t.Fatalf("hosts.example.yaml: %v", err)
	}
	if err := f.Validate(); err != nil || f.Version != 1 || len(f.Hosts) == 0 {
		t.Fatalf("hosts.example.yaml: %d hosts, %v", len(f.Hosts), err)
	}
}

func TestTenantPresets(t *testing.T) {
	f := HostsFile{
		Defaults: Preset{User: "user", Port: 2222, Jump: "vpn"},
		Presets:  map[string]Preset{"farm": {User: "deploy", Jump: "terminal", Identity: "~/.ssh/work"}},
		Hosts: []Host{
			{Name: "vpn", Host: "192.0.2.1", Port: 22},
			{Name: "terminal", Host: "10.0.0.1"},
			{Name: "web", Host: "10.0.0.2", Preset: "farm", Identity: "~/.ssh/web"},
			{Name: "local", Host: "192.0.2.2", Direct: true},
		},
	}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	chain, err := f.Chain("web")
	if err != nil || len(chain) != 3 || chain[0].User != "deploy" || chain[0].Identity != "~/.ssh/web" || chain[0].Port != 2222 ||
		chain[1].User != "user" || chain[2].Name != "vpn" || chain[2].Port != 22 || !chain[2].Direct {
		t.Fatalf("chain: %+v %v", chain, err)
	}
	if h := f.ResolveHost(*f.Find("local")); h.Jump != "" || !h.Direct {
		t.Fatal(h)
	}
	if err := f.Replace("vpn", Host{Name: "gateway", Host: "192.0.2.1"}); err != nil || f.Defaults.Jump != "gateway" {
		t.Fatal(err)
	}
	if err := f.Replace("terminal", Host{Name: "term", Host: "10.0.0.1"}); err != nil || f.Presets["farm"].Jump != "term" {
		t.Fatal(err)
	}
	for _, bad := range []Preset{{Jump: "missing"}, {Jump: "term"}, {Jump: "gateway", Direct: true}, {User: "bad user"}, {Port: 65536}} {
		f.Presets["farm"] = bad
		f.Find("term").Preset = "farm"
		if err := f.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	delete(f.Presets, "farm")
	if err := f.Validate(); err == nil {
		t.Fatal("accepted missing preset")
	}
}
