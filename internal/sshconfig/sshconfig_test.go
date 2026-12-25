package sshconfig

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/config"
)

func TestGenerate(t *testing.T) {
	all := map[string]*config.HostsFile{
		"a": {Hosts: []config.Host{
			{Name: "web", Host: "10.0.0.1", User: "u", Port: 2222, Identity: "~/.ssh/k", Jump: "bastion"},
			{Name: "bastion", Host: "b.example.com"},
			{Name: "db", Host: "10.0.0.2", Auth: "password"},
		}},
		"b": {Hosts: []config.Host{{Name: "web", Host: "10.1.0.1"}}},
	}
	out := string(Generate(all))
	for _, want := range []string{
		"Host a.web\n", "Host b.web\n", "Host a.bastion bastion\n", "ProxyJump a.bastion",
		"IdentitiesOnly yes", "Port 2222", "PreferredAuthentications keyboard-interactive,password",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "Host a.web web") {
		t.Error("ambiguous short alias must not be generated")
	}
}

func effectiveConfig(t *testing.T, generated []byte, alias string) string {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH unavailable")
	}
	path := filepath.Join(t.TempDir(), "ssh_config")
	if err := os.WriteFile(path, generated, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ssh", "-G", "-T", "-F", path, alias).CombinedOutput()
	if err != nil {
		if strings.TrimSpace(string(out)) == fmt.Sprintf("No user exists for uid %d", os.Getuid()) {
			t.Skip("OpenSSH requires a local account for the current UID")
		}
		t.Fatalf("ssh -G %s: %v\n%s", alias, err, out)
	}
	return string(out)
}

func TestExampleLocalForward(t *testing.T) {
	data, err := os.ReadFile("../../docs/hosts.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var f config.HostsFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	generated := Generate(map[string]*config.HostsFile{"global": &f})
	if !strings.Contains(string(generated), "\n  LocalForward 8080 127.0.0.1:80\n") {
		t.Fatal("expected separate LocalForward arguments")
	}
	t.Run("ssh -G", func(t *testing.T) {
		if out := effectiveConfig(t, generated, "global.db1"); strings.Contains(out, "localforward ") {
			t.Error("db1 inherited web1's forward")
		}
		if out := effectiveConfig(t, generated, "global.web1"); !strings.Contains(out, "localforward 8080 [127.0.0.1]:80") {
			t.Error("web1 has no forward from port 8080 to 127.0.0.1:80")
		}
	})
}

func TestRemoteForward(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"8080 127.0.0.1:80", "remoteforward 8080 [127.0.0.1]:80"},
		{"8080", "remoteforward 8080 [socks]:0"},
	} {
		h := config.Host{Name: "web1", Host: "192.0.2.1", Options: map[string]string{"RemoteForward": tc.value}}
		generated := Generate(map[string]*config.HostsFile{"global": {Hosts: []config.Host{h}}})
		if !strings.Contains(string(generated), "\n  RemoteForward "+tc.value+"\n") {
			t.Errorf("expected RemoteForward %s in generated config", tc.value)
		}
		t.Run(tc.value, func(t *testing.T) {
			out := effectiveConfig(t, generated, "global.web1")
			if !strings.Contains(out, tc.want+"\n") {
				t.Errorf("RemoteForward %q: expected %q in ssh -G", tc.value, tc.want)
			}
		})
	}
}

func TestGenerateReservesTenantAliases(t *testing.T) {
	all := map[string]*config.HostsFile{
		"a": {Hosts: []config.Host{
			{Name: "lab.web", Host: "192.0.2.1"},
			{Name: "db.example.com", Host: "192.0.2.2"},
			{Name: "192.0.2.4", Host: "192.0.2.4"},
		}},
		"lab": {Hosts: []config.Host{{Name: "web", Host: "192.0.2.3"}}},
	}
	out := string(Generate(all))
	for _, want := range []string{
		"Host a.lab.web\n  HostName 192.0.2.1\n",
		"Host lab.web web\n  HostName 192.0.2.3\n",
		"Host a.db.example.com db.example.com\n",
		"Host a.192.0.2.4\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestGenerateNumericAliases(t *testing.T) {
	out := string(Generate(map[string]*config.HostsFile{
		"10": {Hosts: []config.Host{
			{Name: "523", Host: "192.0.2.1"},
			{Name: "web", Host: "192.0.2.2", Jump: "523"},
		}},
		"lab": {Hosts: []config.Host{
			{Name: "_10.523", Host: "192.0.2.3"},
			{Name: "10.523", Host: "192.0.2.4"},
			{Name: "0xa.523", Host: "192.0.2.5"},
		}},
	}))
	for _, want := range []string{
		"Host _10.523\n", "ProxyJump _10.523\n",
		"Host lab._10.523\n", "Host lab.10.523\n", "Host lab.0xa.523\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestParse(t *testing.T) {
	in := `Host *
  User global
Host web web-alias
  HostName 10.0.0.1
  User deploy
  Port 2200
  IdentityFile ~/.ssh/id_web
  ProxyJump bastion
  ServerAliveInterval 30
Host bastion
  HostName b.example.com
  ProxyJump none
  ProxyCommand nc %h %p
Match host x
  User nope
Host evil*
  HostName z
`
	hs, _ := Parse(strings.NewReader(in))
	got := map[string]Imported{}
	for _, h := range hs {
		got[h.Host.Name] = h
	}
	w := got["web"].Host
	if w.Host != "10.0.0.1" || w.User != "deploy" || w.Port != 2200 || w.Jump != "bastion" || w.Options["ServerAliveInterval"] != "30" {
		t.Fatalf("web: %+v", w)
	}
	if _, ok := got["web-alias"]; !ok {
		t.Error("second pattern of a Host line should be imported")
	}
	b := got["bastion"]
	if !b.Host.Direct || b.Host.Jump != "" {
		t.Fatal("ProxyJump none should disable inheritance")
	}
	if _, ok := b.Host.Options["ProxyCommand"]; ok || len(b.Warnings) == 0 {
		t.Errorf("ProxyCommand must be dropped with a warning: %+v", b)
	}
	if _, ok := got["evil*"]; ok {
		t.Error("wildcards must be skipped")
	}
}

func TestParseInlineComments(t *testing.T) {
	in := `Host web1 # production
  HostName=192.0.2.1 # address
  Port 2222	# custom
  IdentityFile "~/.ssh/key #1" # primary
  UserKnownHostsFile ~/.ssh/known#hosts # local
  ControlPath '~/.ssh/control #1' # socket
  CertificateFile ~/.ssh/cert\ #1 # certificate
`
	hs, warnings := Parse(strings.NewReader(in))
	if len(hs) != 1 || len(warnings) != 0 || len(hs[0].Warnings) != 0 {
		t.Fatalf("hosts %+v, warnings %v", hs, warnings)
	}
	h := hs[0].Host
	if h.Name != "web1" || h.Host != "192.0.2.1" || h.Port != 2222 || h.Identity != "~/.ssh/key #1" ||
		h.Options["UserKnownHostsFile"] != "~/.ssh/known#hosts" || h.Options["ControlPath"] != "~/.ssh/control #1" ||
		h.Options["CertificateFile"] != "~/.ssh/cert #1" {
		t.Fatalf("imported host: %+v", h)
	}
}

func TestSync(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveHosts("lab", &config.HostsFile{Version: 1, Hosts: []config.Host{{Name: "web1", Host: "10.0.0.1"}}}); err != nil {
		t.Fatal(err)
	}
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	hosts := filepath.Join(home, ".config", "sx", "tenants", "lab", "hosts.yaml")
	_ = os.WriteFile(hosts, []byte("version: 1\nhosts:\n  - name: web1\n    host: 10.0.0.1\n  - name: web2\n    host: 10.0.0.2\n"), 0o600)
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(home, ".config", "sx", "ssh_config")
	if out, _ := os.ReadFile(gen); !strings.Contains(string(out), "Host lab.web2") {
		t.Fatalf("hand-added host missing:\n%s", out)
	}
	if err := config.CreateTenant("other"); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveHosts("other", &config.HostsFile{Version: 1, Hosts: []config.Host{{Name: "db", Host: "192.0.2.43"}}}); err != nil {
		t.Fatal(err)
	}
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	if out, err := os.ReadFile(gen); err != nil || !strings.Contains(string(out), "Host other.db") {
		t.Fatalf("missing other tenant: %s, %v", out, err)
	}
	other := filepath.Join(home, ".config", "sx", "tenants", "other", "hosts.yaml")
	if err := os.WriteFile(other, []byte("hosts: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hosts, []byte("version: 1\nhosts:\n  - name: web1\n    host: 192.0.2.42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Sync(); !errors.Is(err, ErrBrokenTenants) {
			t.Fatalf("broken tenant: %v", err)
		}
		out, err := os.ReadFile(gen)
		if err != nil || !strings.Contains(string(out), "HostName 192.0.2.42") || strings.Contains(string(out), "lab.web2") || strings.Contains(string(out), "tenant other") {
			t.Fatalf("stale or broken tenant config: %s, %v", out, err)
		}
	}
}

func TestInclude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	_ = os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	cfg := filepath.Join(home, ".ssh", "config")
	_ = os.WriteFile(cfg, []byte("Host x\n  User y\n"), 0o600)
	if HasInclude() {
		t.Fatal("unexpected include")
	}
	if _, err := AddInclude(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg)
	if !HasInclude() || !strings.HasPrefix(strings.TrimLeft(string(b), "# sx\n"), "") || !strings.Contains(string(b), "Host x\n  User y") {
		t.Fatalf("after add:\n%s", b)
	}
	if idx := strings.Index(string(b), "Include"); idx > strings.Index(string(b), "Host x") {
		t.Fatal("Include must come before Host blocks")
	}
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(cfg)
	if HasInclude() || !strings.Contains(string(b), "Host x") {
		t.Fatalf("after remove:\n%s", b)
	}
}

func TestIncludeForms(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfg := filepath.Join(home, ".ssh", "config")
	if err := os.Mkdir(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	const ours = "~/.config/sx/ssh_config"
	for _, tc := range []struct {
		line     string
		ours     bool
		replaced string
	}{
		{"Include " + ours, true, "Include /p"},
		{"  include=\"" + ours + "\" # hosts of sx", true, "Include /p"},
		{"Include work " + ours + " \"my hosts\"", true, `Include work /p "my hosts"`},
		{"Include work # " + ours, false, "Include work # " + ours},
		{"# Include " + ours, false, "# Include " + ours},
	} {
		if got, ok := replaceInclude(tc.line, "/p"); ok != tc.ours || got != tc.replaced {
			t.Errorf("%q: %q, %v", tc.line, got, ok)
		}
		if err := os.WriteFile(cfg, []byte(tc.line+"\nHost x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if HasInclude() != tc.ours {
			t.Errorf("%q: HasInclude is %v", tc.line, !tc.ours)
		}
	}

	if err := os.WriteFile(cfg, []byte("Include work "+ours+"\nHost x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(cfg); string(b) != "Include work\nHost x\n" {
		t.Errorf("after remove:\n%s", b)
	}
}

// TestIncludeSymlink: a symlinked ~/.ssh/config stays a link, its target
// gets the Include (group and other access dropped), and its directory is
// left alone.
func TestIncludeSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	dots := filepath.Join(home, "dotfiles")
	if err := os.Mkdir(dots, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dots, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dots, "ssh_config")
	if err := os.WriteFile(target, []byte("Host x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(home, ".ssh", "config")
	if err := os.Symlink(target, cfg); err != nil {
		t.Fatal(err)
	}
	check := func(stage string, include bool) {
		t.Helper()
		if st, err := os.Lstat(cfg); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s: ~/.ssh/config is no longer a symlink", stage)
		}
		st, _ := os.Stat(target)
		b, _ := os.ReadFile(target)
		if st.Mode().Perm() != 0o600 || strings.Contains(string(b), "Include") != include {
			t.Fatalf("%s: target %o:\n%s", stage, st.Mode().Perm(), b)
		}
		if st, _ := os.Stat(dots); st.Mode().Perm() != 0o755 {
			t.Fatalf("%s: dotfiles dir mode %o", stage, st.Mode().Perm())
		}
	}
	if _, err := AddInclude(); err != nil {
		t.Fatal(err)
	}
	check("add", true)
	if err := RemoveInclude(); err != nil {
		t.Fatal(err)
	}
	check("remove", false)
}

// TestParseLongLines: a line longer than bufio's default 64 KiB does not
// silently end the import; one past maxLine is reported.
func TestParseLongLines(t *testing.T) {
	long := "# " + strings.Repeat("x", 100<<10)
	got, warn := Parse(strings.NewReader("Host a\n" + long + "\nHost b\n  User u\n"))
	if len(got) != 2 || got[1].Host.Name != "b" || got[1].Host.User != "u" || len(warn) != 0 {
		t.Fatalf("100 KiB line: hosts %+v, warnings %v", got, warn)
	}
	huge := "# " + strings.Repeat("x", maxLine)
	got, warn = Parse(strings.NewReader("Host a\n" + huge + "\nHost b\n"))
	if len(got) != 1 || len(warn) != 1 || !strings.Contains(warn[0], "line 2:") || !strings.Contains(warn[0], "not read") {
		t.Fatalf("huge line: hosts %+v, warnings %v", got, warn)
	}
}

func TestMultiArgumentOptions(t *testing.T) {
	for _, tc := range []struct{ key, value, want string }{
		{"AddKeysToAgent", "confirm 1h", "addkeystoagent confirm 3600"},
		{"IPQoS", "af21 cs1", "ipqos af21 cs1"},
		{"LocalForward", "8080 127.0.0.1:80", "localforward 8080 [127.0.0.1]:80"},
		{"RemoteForward", "8080 127.0.0.1:80", "remoteforward 8080 [127.0.0.1]:80"},
		{"SendEnv", "LANG LC_*", "sendenv LANG\nsendenv LC_*"},
		{"SetEnv", "FOO=one BAR=two", "setenv FOO=one\nsetenv BAR=two"},
		{"SetEnv", "FOO=one two", "setenv FOO=one two"},
		{"SetEnv", "LABEL=one #two", "setenv LABEL=one #two"},
		{"SetEnv", "LABEL=one #id=2", "setenv LABEL=one #id=2"},
		{"SetEnv", "LABEL='one #two' MODE=test", "setenv LABEL=one #two\nsetenv MODE=test"},
		{"UserKnownHostsFile", "/tmp/one /tmp/two", "userknownhostsfile /tmp/one /tmp/two"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			h := config.Host{Name: "web1", Host: "192.0.2.11", Options: map[string]string{tc.key: tc.value}}
			if err := h.Validate(); err != nil {
				t.Fatal(err)
			}
			generated := Generate(map[string]*config.HostsFile{
				"global": {Hosts: []config.Host{h}},
				"lab":    {Hosts: []config.Host{{Name: "web2", Host: "192.0.2.12"}}},
			})
			if tc.key == "UserKnownHostsFile" && !strings.Contains(string(generated), "\n  "+tc.key+" "+tc.value+"\n") {
				t.Errorf("expected separate arguments in\n%s", generated)
			}
			if out := effectiveConfig(t, generated, "lab.web2"); !strings.Contains(out, "\nhostname 192.0.2.12\n") {
				t.Error("cannot resolve the other tenant's host")
			}
			if out := effectiveConfig(t, generated, "global.web1"); !strings.Contains(out, "\n"+tc.want+"\n") {
				t.Errorf("ssh -G: missing %q", tc.want)
			}
		})
	}
}

func TestKnownHostsPaths(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"/tmp/my hosts", `"/tmp/my hosts"`},
		{"~/.ssh/hosts #1", `"~/.ssh/hosts #1"`},
		{"my hosts", `"my hosts"`},
		{"/tmp/one ~/.ssh/two", "/tmp/one ~/.ssh/two"},
		{"'/tmp/my hosts' /tmp/other", `"/tmp/my hosts" /tmp/other`},
		{"'one' 'two'", "one two"},
	} {
		if got := optionValue("UserKnownHostsFile", tc.value); got != tc.want {
			t.Errorf("UserKnownHostsFile %q: got %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestImportRelativeKnownHosts(t *testing.T) {
	hosts, _ := Parse(strings.NewReader("Host web\n  UserKnownHostsFile one two # comment\n"))
	if len(hosts) != 1 {
		t.Fatalf("got %d hosts, want 1", len(hosts))
	}
	h := hosts[0].Host
	generated := Generate(map[string]*config.HostsFile{"lab": {Hosts: []config.Host{h}}})
	if !strings.Contains(string(generated), "\n  UserKnownHostsFile one two\n") {
		t.Fatalf("lost relative paths in\n%s", generated)
	}
}

func TestImportOptionArguments(t *testing.T) {
	hosts, _ := Parse(strings.NewReader("Host web\n  SetEnv FOO=\"one two\" BAR=three\n  UserKnownHostsFile \"/tmp/my hosts\" /tmp/other\n"))
	h := hosts[0].Host
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	generated := Generate(map[string]*config.HostsFile{"lab": {Hosts: []config.Host{h}}})
	out := effectiveConfig(t, generated, "lab.web")
	if !strings.Contains(out, "\nsetenv FOO=one two\nsetenv BAR=three\n") || !strings.Contains(string(generated), "UserKnownHostsFile \"/tmp/my hosts\" /tmp/other\n") {
		t.Fatalf("lost argument boundaries in\n%s", generated)
	}
}

func TestImportFirstValue(t *testing.T) {
	const first = "Host blue green\n  HostName blue\n  User deploy\n  Port 2222\n"
	const host, user, port = "  hostname 192.0.2.20\n", "  USER user\n", "  Port 22\n"
	for _, repeat := range []string{host, user, port, host + user + port} {
		source := first + repeat + "Host red\n  HostName 192.0.2.30\n  User user\n  Port 2223\n"
		hosts, warnings := Parse(strings.NewReader(source))
		if len(hosts) != 3 || len(warnings) != 0 {
			t.Fatalf("hosts: %+v, warnings: %v", hosts, warnings)
		}
		for _, im := range hosts[:2] {
			if h := im.Host; h.Host != "blue" || h.User != "deploy" || h.Port != 2222 {
				t.Errorf("repeating %q changed the destination: %+v", repeat, h)
			}
		}
		if h := hosts[2].Host; h.Host != "192.0.2.30" || h.User != "user" || h.Port != 2223 {
			t.Errorf("next block: %+v", h)
		}
		t.Run("OpenSSH", func(t *testing.T) {
			f := &config.HostsFile{Hosts: []config.Host{hosts[0].Host}}
			generated := Generate(map[string]*config.HostsFile{"lab": f})
			before := effectiveConfig(t, []byte(source), "blue")
			after := effectiveConfig(t, generated, "lab.blue")
			for _, line := range strings.Split(before, "\n") {
				key, _, _ := strings.Cut(line, " ")
				switch key {
				case "hostname", "user", "port":
					if !strings.Contains(after, "\n"+line+"\n") {
						t.Errorf("missing %q after import", line)
					}
				}
			}
		})
	}
}
