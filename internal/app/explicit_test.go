package app

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// resolvingSSH makes Session.Run print what OpenSSH resolves. OpenSSH finds
// ~/.ssh/config through the passwd entry, not $HOME, so the script passes the
// fixture explicitly.
func resolvingSSH(t *testing.T) {
	t.Helper()
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("OpenSSH unavailable")
	}
	out, err := exec.Command(ssh, "-G", "-F", "/dev/null", "192.0.2.1").CombinedOutput()
	if err != nil {
		if strings.HasPrefix(string(out), "No user exists for uid") {
			t.Skip("OpenSSH requires a local account for the current UID")
		}
		t.Fatalf("ssh -G: %v\n%s", err, out)
	}
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in *" -F "*) ;; *) set -- -F "$HOME/.ssh/config" "$@" ;; esac
case " $* " in *" -G "*) ;; *) set -- -G "$@" ;; esac
exec '%s' "$@"
`, ssh)
	if err := os.WriteFile(SSHProg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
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

func resolve(t *testing.T, r Request) map[string]string {
	t.Helper()
	s, err := Prepare(r)
	if err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code, err := s.Run(t.Context(), nil, &out, &stderr, false); err != nil || code != 0 {
		t.Fatalf("%s: exit %d, %v\n%s", r.Target, code, err, stderr.String())
	}
	got := map[string]string{}
	for _, l := range strings.Split(out.String(), "\n") {
		k, v, _ := strings.Cut(l, " ")
		if _, ok := got[k]; !ok {
			got[k] = v
		}
	}
	return got
}

// hopAddress is what the ProxyJump child of the session's ssh, which gets the
// same -F, resolves for a hop.
func hopAddress(t *testing.T, s *Session, hop string) string {
	t.Helper()
	base, remove, err := runner.ExplicitArgs(t.Context(), s.base, s.literal)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	out, err := exec.Command(SSHProg, append(base, hop)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	var host, port string
	for _, l := range strings.Split(string(out), "\n") {
		switch k, v, _ := strings.Cut(l, " "); k {
		case "hostname":
			host = v
		case "port":
			port = v
		}
	}
	return host + ":" + port
}

func noPrivateConfig(t *testing.T) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(paths.RuntimeDir(), "ssh-config-*")); len(left) != 0 {
		t.Errorf("private configuration left: %v", left)
	}
}

func TestExplicitAddressIgnoresOtherTenants(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	system := filepath.Join(t.TempDir(), "system_config")
	writeFile(t, system, "Host *\n  ServerAliveCountMax 7\n")
	old := sshconfig.SystemConfig
	sshconfig.SystemConfig = system
	t.Cleanup(func() { sshconfig.SystemConfig = old })

	for tenant, hosts := range map[string][]config.Host{
		"lab": {{Name: "gate", Host: "198.51.100.1", User: "user"}},
		"old": {
			{Name: "oldgate", Host: "198.51.100.9", User: "user"},
			{Name: "192.0.2.10", Host: "192.0.2.10", Port: 2222, Jump: "oldgate"},
			{Name: "db.example", Host: "192.0.2.11", Port: 2222, Jump: "oldgate"},
			{Name: "db", Host: "192.0.2.12", Port: 2222, Jump: "oldgate"},
		},
	} {
		if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: hosts}); err != nil {
			t.Fatal(err)
		}
	}
	targets := []string{"192.0.2.10", "user@192.0.2.10", "db.example", "user@db.example", "user@db"}
	userConfig := "Include " + paths.GeneratedSSHConfig() + "\n\nHost db.example 192.0.2.10 db\n  ConnectTimeout 33\n"

	for _, tc := range []struct {
		name, config string
		args         []string
		jump         string
	}{
		{"include", userConfig, nil, ""},
		{"include and saved jump", userConfig, []string{"-J", "gate"}, "lab.gate"},
		{"saved jump", "", []string{"-J", "gate"}, "lab.gate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, paths.UserSSHConfig(), tc.config)
			for _, target := range targets {
				r := Request{Tenant: "lab", Target: target, Args: append(tc.args[:len(tc.args):len(tc.args)], "--", "hostname")}
				routes, err := Preview(r, Selection{}, false)
				if err != nil {
					t.Fatal(err)
				}
				got := resolve(t, r)
				if got["hostname"] != routes[0].Host || got["port"] != fmt.Sprint(routes[0].Port) || got["proxyjump"] != tc.jump {
					t.Errorf("%s: connects to %s:%s via %q, preview %+v", target, got["hostname"], got["port"], got["proxyjump"], routes[0])
				}
				if tc.config != "" && got["connecttimeout"] != "33" {
					t.Errorf("%s: the user's own Host block is not applied", target)
				}
				if tc.config != "" && strings.Contains(target, "db") && got["serveralivecountmax"] != "7" {
					t.Errorf("%s: the system configuration is not applied", target)
				}
			}
		})
	}

	t.Run("qualified and unrelated aliases", func(t *testing.T) {
		writeFile(t, paths.UserSSHConfig(), userConfig)
		got := resolve(t, Request{Tenant: "old", Target: "192.0.2.10", SavedOnly: true, Args: []string{"--", "hostname"}})
		if got["port"] != "2222" || got["proxyjump"] != "old.oldgate" {
			t.Errorf("saved host: port %s via %q", got["port"], got["proxyjump"])
		}
		for _, alias := range []string{"old.192.0.2.10", "old.db.example", "db.example"} {
			out, err := exec.Command(SSHProg, alias).Output()
			if err != nil || !strings.Contains(string(out), "\nport 2222\n") || !strings.Contains(string(out), "\nproxyjump old.oldgate\n") {
				t.Errorf("ssh %s does not use the saved host: %v", alias, err)
			}
		}
	})
}

func TestNumericAliasRoutes(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("10", &config.HostsFile{Hosts: []config.Host{
		{Name: "0.2.11", Host: "192.0.2.99", User: "user", Port: 2222},
		{Name: "gate", Host: "192.0.2.1", User: "user"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, userConfig := range []string{"", "Include " + paths.GeneratedSSHConfig() + "\n"} {
		writeFile(t, paths.UserSSHConfig(), userConfig)
		for _, tc := range []struct{ target, jump, host string }{
			{"user@10.0.2.11", "gate", "10.0.2.11"},
			{"0.2.11", "gate", "192.0.2.99"},
			{"user@10.0.2.11", "0.2.11", "10.0.2.11"},
			{"0.2.11", "user@10.0.2.11", "192.0.2.99"},
		} {
			r := Request{Tenant: "10", Target: tc.target, Args: []string{"-J", tc.jump, "--", "hostname"}}
			routes, err := Preview(r, Selection{}, false)
			if err != nil {
				t.Fatal(err)
			}
			route := routes[0]
			got := resolve(t, r)
			if route.Host != tc.host || got["hostname"] != route.Host || got["port"] != fmt.Sprint(route.Port) {
				t.Errorf("%s -J %s: ssh resolves %s:%s, preview %+v", tc.target, tc.jump, got["hostname"], got["port"], route)
			}
			s, err := Prepare(r)
			if err != nil {
				t.Fatal(err)
			}
			_, hop, _, err := config.ParseAddress(got["proxyjump"])
			if err != nil || len(route.Jumps) != 1 {
				t.Fatalf("ssh jump %q, preview %+v", got["proxyjump"], route)
			}
			jump := route.Jumps[0]
			if addr := hopAddress(t, s, hop); addr != fmt.Sprintf("%s:%d", jump.Host, jump.Port) {
				t.Errorf("%s -J %s: ssh jumps via %s, preview %+v", tc.target, tc.jump, addr, jump)
			}
		}
	}
}

func TestExplicitJumpIgnoresShortAlias(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	for tenant, h := range map[string]config.Host{
		"lab": {Name: "web", Host: "192.0.2.5"},
		"old": {Name: "gw.example", Host: "198.51.100.9", Port: 2222},
	} {
		if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: []config.Host{h}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, userConfig := range []string{"", "Include " + paths.GeneratedSSHConfig() + "\n"} {
		writeFile(t, paths.UserSSHConfig(), userConfig)
		for _, target := range []string{"web", "user@192.0.2.20"} {
			s, err := Prepare(Request{Tenant: "lab", Target: target, Args: []string{"-J", "192.0.2.9,user@gw.example"}})
			if err != nil {
				t.Fatal(err)
			}
			// ssh starts the jump connection with the same -F.
			if got := hopAddress(t, s, "gw.example"); got != "gw.example:22" {
				t.Errorf("%s, config %q: the jump address takes settings of a saved host: %s", target, userConfig, got)
			}
		}
	}
}

func TestJumpListNamesTenantHosts(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	for tenant, hosts := range map[string][]config.Host{
		"lab": {
			{Name: "edge", Host: "198.51.100.3"},
			{Name: "gate", Host: "198.51.100.1", Port: 2201, Jump: "edge"},
			{Name: "inner", Host: "198.51.100.2", Port: 2202},
			{Name: "web", Host: "192.0.2.5"},
		},
		"old": {
			{Name: "gw.example", Host: "198.51.100.9", Port: 2222},
			{Name: "inner", Host: "198.51.100.8"},
		},
	} {
		if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: hosts}); err != nil {
			t.Fatal(err)
		}
	}
	for _, userConfig := range []string{"", "Include " + paths.GeneratedSSHConfig() + "\n"} {
		writeFile(t, paths.UserSSHConfig(), userConfig)
		for _, target := range []string{"web", "user@192.0.2.20"} {
			for _, tc := range []struct {
				list, passed string
				hops         map[string]string
				preview      string
			}{
				{"gate,inner", "lab.gate,lab.inner",
					map[string]string{"lab.gate": "198.51.100.1:2201", "lab.inner": "198.51.100.2:2202"},
					"198.51.100.3:22 198.51.100.1:2201 198.51.100.2:2202"},
				{"gate,user@gw.example", "lab.gate,user@gw.example",
					map[string]string{"lab.gate": "198.51.100.1:2201", "gw.example": "gw.example:22"},
					"198.51.100.3:22 198.51.100.1:2201 gw.example:22"},
				{"user@gw.example,gate", "user@gw.example,lab.gate",
					map[string]string{"lab.gate": "198.51.100.1:2201", "gw.example": "gw.example:22"},
					"gw.example:22 198.51.100.1:2201"},
			} {
				r := Request{Tenant: "lab", Target: target, Args: []string{"-J", tc.list, "--", "hostname"}}
				if got := resolve(t, r)["proxyjump"]; got != tc.passed {
					t.Errorf("%s -J %s: ssh jumps via %q", target, tc.list, got)
				}
				s, err := Prepare(r)
				if err != nil {
					t.Fatal(err)
				}
				for hop, want := range tc.hops {
					if got := hopAddress(t, s, hop); got != want {
						t.Errorf("%s -J %s: %s is %s, want %s", target, tc.list, hop, got, want)
					}
				}
				routes, err := Preview(r, Selection{}, false)
				if err != nil {
					t.Fatal(err)
				}
				var jumps []string
				for _, j := range routes[0].Jumps {
					jumps = append(jumps, fmt.Sprintf("%s:%d", j.Host, j.Port))
				}
				if got := strings.Join(jumps, " "); got != tc.preview {
					t.Errorf("%s -J %s: preview %s, want %s", target, tc.list, got, tc.preview)
				}
			}
		}
	}
	noPrivateConfig(t)
}

// TestExplicitKeepsUnrelatedAliases: the user's own block for the address can
// name another short alias.
func TestExplicitKeepsUnrelatedAliases(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("old", &config.HostsFile{Hosts: []config.Host{
		{Name: "gate", Host: "198.51.100.1", Port: 2201},
		{Name: "db.example", Host: "192.0.2.11", Port: 2222},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Include "+paths.GeneratedSSHConfig()+"\n\nHost db.example\n  ProxyJump gate\n")
	r := Request{Tenant: "lab", Target: "user@db.example"}
	if got := resolve(t, r); got["port"] != "22" || got["proxyjump"] != "gate" {
		t.Errorf("port %s via %q", got["port"], got["proxyjump"])
	}
	s, err := Prepare(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := hopAddress(t, s, "gate"); got != "198.51.100.1:2201" {
		t.Errorf("gate is %s", got)
	}
}

func TestExplicitAddressIgnoresCase(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("old", &config.HostsFile{Hosts: []config.Host{{Name: "db.example", Host: "192.0.2.11", Port: 2222}}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Include "+paths.GeneratedSSHConfig()+"\n\nMatch final\n  ConnectTimeout 33\n")
	if got := resolve(t, Request{Tenant: "lab", Target: "user@DB.example"}); got["port"] != "22" || got["connecttimeout"] != "33" {
		t.Errorf("port %s, timeout %s", got["port"], got["connecttimeout"])
	}
}

func TestExplicitConfigRemoved(t *testing.T) {
	e := setup(t)
	if err := config.SaveHosts("old", &config.HostsFile{Hosts: []config.Host{{Name: "db.example", Host: "192.0.2.11"}}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Include "+paths.GeneratedSSHConfig()+"\n")
	r := Request{Tenant: "lab", Target: "user@db.example", Args: []string{"--", "hostname"}}
	prepared := func() *Session {
		s, err := Prepare(r)
		if err != nil {
			t.Fatal(err)
		}
		noPrivateConfig(t)
		return s
	}

	t.Setenv("FAKE_MODE", "exit0")
	if code, err := prepared().Run(t.Context(), nil, &bytes.Buffer{}, &bytes.Buffer{}, false); code != 0 || err != nil {
		t.Fatalf("exit %d, %v", code, err)
	}
	if argv := strings.Join(e.argv(), " "); !strings.Contains(argv, "-F "+paths.RuntimeDir()+"/ssh-config-") {
		t.Fatalf("argv %s", argv)
	}
	noPrivateConfig(t)

	t.Setenv("FAKE_MODE", "hang")
	s := prepared()
	if err := s.Start(24, 80); err != nil {
		t.Fatal(err)
	}
	if running, _ := filepath.Glob(filepath.Join(paths.RuntimeDir(), "ssh-config-*", "config")); len(running) != 1 {
		t.Errorf("private configuration of a running session: %v", running)
	}
	s.Cancel()
	s.Finish()
	noPrivateConfig(t)

	SSHProg = filepath.Join(t.TempDir(), "missing")
	if err := prepared().Start(24, 80); err == nil {
		t.Fatal("started without ssh")
	}
	noPrivateConfig(t)
	if _, err := prepared().Run(t.Context(), nil, &bytes.Buffer{}, &bytes.Buffer{}, false); err == nil {
		t.Fatal("ran without ssh")
	}
	noPrivateConfig(t)
}

func TestJumpListPasswords(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	f := config.HostsFile{
		Defaults: config.Preset{User: "user", Jump: "edge"},
		Presets:  map[string]config.Preset{"vpn": {Jump: "inner"}},
		Hosts: []config.Host{
			{Name: "edge", Host: "192.0.2.1", Auth: "password"},
			{Name: "inner", Host: "192.0.2.2", Auth: "password", Port: 2222},
			{Name: "gate", Host: "192.0.2.3", Preset: "vpn"},
			{Name: "key", Host: "192.0.2.4", Direct: true},
			{Name: "web", Host: "192.0.2.5", Auth: "password"},
		},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveHosts("old", &config.HostsFile{Hosts: []config.Host{
		{Name: "edge", Host: "198.51.100.1", User: "user", Auth: "password"},
		{Name: "inner", Host: "198.51.100.2", User: "deploy", Jump: "edge", Auth: "password"},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.VaultFile(), "")
	const (
		edge  = "user@192.0.2.1:22"
		inner = "user@192.0.2.2:2222"
		gate  = "user@192.0.2.3:22"
		key   = "user@192.0.2.4:22"
	)
	for _, tc := range []struct{ target, args, proxy, jumps, passwords string }{
		{"key", "-J edge,inner", "lab.edge,lab.inner", edge + " " + inner, "edge inner"},
		{"key", "-J lab.gate", "lab.gate", edge + " " + inner + " " + gate, "edge inner"},
		{"key", "-Jlab.gate,edge", "lab.gate,lab.edge", edge + " " + inner + " " + gate + " " + edge, "edge inner edge"},
		{"web", "-J key,lab.inner", "lab.key,lab.inner", key + " " + inner, "inner web"},
		{"web", "-l deploy -J key,gate", "lab.key,lab.gate", key + " " + gate, ""},
		{"key", "-J deploy@lab.inner,gate", "deploy@lab.inner,lab.gate", edge + " deploy@192.0.2.2:2222 " + gate, "edge"},
		{"key", "-J key,lab.inner:2223", "lab.key,lab.inner:2223", key + " user@192.0.2.2:2223", ""},
		{"key", "-J key,inner,inner", "lab.key,lab.inner,lab.inner", key + " " + inner + " " + inner, "inner inner"},
		{"web", "-J web,edge", "lab.web,lab.edge", edge + " user@192.0.2.5:22 " + edge, "edge web edge web"},
		{"key", "-J none", "", "", ""},
		{"key", "-J none,gate", "none,lab.gate", gate, ""},
		{"key", "-J inner,2001:db8::2", "lab.inner,[2001:db8::2]", edge + " " + inner + " @2001:db8::2:22", "edge inner"},
		{"key", "-J deploy@192.0.2.2:2222,gate", "deploy@192.0.2.2:2222,lab.gate", "deploy@192.0.2.2:2222 " + gate, ""},
		{"user@192.0.2.6", "-J deploy@[2001:db8::1]:2200,user@192.0.2.2:2222", "deploy@[2001:db8::1]:2200,lab.inner", "deploy@2001:db8::1:2200 " + inner, "inner"},
		{"user@192.0.2.6", "-J old.inner,gate", "old.inner,lab.gate", "user@198.51.100.1:22 deploy@198.51.100.2:22 " + gate, ""},
	} {
		t.Run(tc.target+" "+tc.args, func(t *testing.T) {
			r := Request{Tenant: "lab", Target: tc.target, Args: strings.Fields(tc.args + " -- hostname")}
			routes, err := Preview(r, Selection{}, false)
			if err != nil {
				t.Fatal(err)
			}
			var jumps []string
			for _, j := range routes[0].Jumps {
				jumps = append(jumps, fmt.Sprintf("%s@%s:%d", j.User, j.Host, j.Port))
			}
			if strings.Join(jumps, " ") != tc.jumps || routes[0].NeedsVault != (tc.passwords != "") {
				t.Errorf("preview %+v, want %q with passwords %q", routes[0], tc.jumps, tc.passwords)
			}
			s, err := Prepare(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := resolve(t, r)["proxyjump"]; got != tc.proxy {
				t.Errorf("ssh -G proxyjump %q, want %q", got, tc.proxy)
			}
			pw := map[string]string{}
			for _, name := range s.PasswordHosts() {
				pw[name] = name
			}
			if err := s.UsePasswords(pw); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, c := range s.creds {
				names = append(names, c.Password)
				if h := f.Find(c.Password); h == nil || h.Host != c.HostName || c.User != "user" {
					t.Errorf("unexpected credential for %s@%s", c.User, c.HostName)
				}
			}
			if strings.Join(names, " ") != tc.passwords {
				t.Errorf("credentials %q, want %q", names, tc.passwords)
			}
		})
	}
}
