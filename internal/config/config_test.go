package config

import (
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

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
		"h":                {"", "h", 0},
		"u@h:2222":         {"u", "h", 2222},
		"[fe80::1]:22":     {"", "fe80::1", 22},
		"root@example.com": {"root", "example.com", 0},
	}
	for in, w := range cases {
		u, h, p, err := ParseAddress(in)
		if err != nil || u != w[0] || h != w[1] || p != w[2] {
			t.Errorf("%s -> %q %q %d %v", in, u, h, p, err)
		}
	}
	for _, in := range []string{"", "u@h:99999", "u@h:x", "[2001:db8::1]suffix", "user@[2001:db8::1]suffix", "[2001:db8::1]:"} {
		if _, _, _, err := ParseAddress(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
	for in, want := range map[string]string{"@host": "empty user", "user@@host": "invalid user"} {
		if _, _, _, err := ParseAddress(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error = %v, want %q", in, err, want)
		}
	}
}

func TestCurrentTenantAndMigrate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if CurrentTenant("") != DefaultTenant || DefaultTenant != "def" {
		t.Fatal("first start must use def")
	}
	if CurrentTenant("lab") != "lab" {
		t.Fatal("flag must win")
	}
	// sx <= 0.2: "default" goes straight to "def"
	legacy := func(name string) {
		t.Helper()
		if err := CreateTenant(name); err != nil {
			t.Fatal(err)
		}
		if err := SaveHosts(name, &HostsFile{Hosts: []Host{{Name: "a", Host: "h"}}}); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(paths.TenantState(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := SetCurrentTenant(name); err != nil {
			t.Fatal(err)
		}
	}
	check := func(old string) {
		t.Helper()
		moved, err := MigrateDefault()
		if err != nil || !moved {
			t.Fatalf("migrate %s: %v %v", old, moved, err)
		}
		if TenantExists(old) || !TenantExists("def") {
			t.Fatalf("tenant dir %s not renamed", old)
		}
		if _, err := os.Stat(paths.TenantState("def")); err != nil {
			t.Fatal("state dir not renamed")
		}
		if f, err := LoadHosts("def"); err != nil || f.Find("a") == nil {
			t.Fatalf("hosts lost: %v", err)
		}
		if CurrentTenant("") != "def" {
			t.Fatal("current not updated")
		}
		if moved, _ := MigrateDefault(); moved {
			t.Fatal("second migration must be a no-op")
		}
	}
	legacy("default")
	check("default")

	// sx 0.3..0.19: "global" wins over an ordinary "default"
	if err := RemoveTenant("def"); err != nil {
		t.Fatal(err)
	}
	if err := CreateTenant("default"); err != nil {
		t.Fatal(err)
	}
	legacy("global")
	check("global")
	if !TenantExists("default") {
		t.Fatal("an ordinary default must stay")
	}

	// a "global" created later is an ordinary tenant
	if err := CreateTenant("global"); err != nil {
		t.Fatal(err)
	}
	if moved, _ := MigrateDefault(); moved || !TenantExists("global") {
		t.Fatal("global must stay when def exists")
	}
	if err := SetCurrentTenant("gone"); err != nil {
		t.Fatal(err)
	}
	if CurrentTenant("") != "def" {
		t.Fatal("missing last tenant must fall back to def")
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
