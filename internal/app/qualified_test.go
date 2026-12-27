package app

import (
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestLiteralDestinationWithQualifiedAlias(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	for tenant, h := range map[string]config.Host{
		"global": {Name: "gate", Host: "192.0.2.1"},
		"lab":    {Name: "example.com", Host: "192.0.2.99", Port: 2222},
	} {
		if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: []config.Host{h}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, include := range []string{"", "Include " + paths.GeneratedSSHConfig() + "\n"} {
		writeFile(t, paths.UserSSHConfig(), include)
		for _, host := range []string{"lab.example.com", "LAB.example.com", "192.0.2.20"} {
			r := Request{Tenant: "global", Target: "user@" + host, Args: []string{"-J", "gate", "--", "hostname"}}
			routes, err := Preview(r, Selection{}, false)
			if err != nil {
				t.Fatal(err)
			}
			if include != "" {
				direct := r
				direct.Args = []string{"--", "hostname"}
				if got := resolve(t, direct); !strings.EqualFold(got["hostname"], host) || got["port"] != "22" {
					t.Errorf("direct %s resolved to %s:%s", host, got["hostname"], got["port"])
				}
			}
			got := resolve(t, r)
			if !strings.EqualFold(got["hostname"], host) || got["port"] != "22" || got["proxyjump"] != "global.gate" || routes[0].Host != host || routes[0].Port != 22 {
				t.Errorf("include %q: preview %+v, ssh %s:%s via %s", include, routes, got["hostname"], got["port"], got["proxyjump"])
			}
		}
	}
}

func TestLiteralDestinationConflictsWithJump(t *testing.T) {
	setup(t)
	f := config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1"}}}
	if err := config.SaveHosts("global", &f); err != nil {
		t.Fatal(err)
	}
	r := Request{Tenant: "global", Target: "user@global.gate", Args: []string{"-J", "gate", "--", "hostname"}}
	if _, err := Prepare(r); err == nil {
		t.Fatal("accepted an ambiguous route")
	}
	if _, err := Preview(r, Selection{}, false); err == nil {
		t.Fatal("preview accepted an ambiguous route")
	}
}

func TestLiteralDestinationDuringPublication(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	f := config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1"}}}
	if err := config.SaveHosts("global", &f); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "")
	t.Setenv("GENERATED", paths.GeneratedSSHConfig())
	writeFile(t, SSHProg, `#!/bin/sh
case " $* " in
 *" -G "*) printf 'Host lab.example.com\n  HostName 192.0.2.99\n  Port 2222\n' > "$GENERATED"; exit 0 ;;
esac
exec ssh -G "$@"
`)
	r := Request{Tenant: "global", Target: "lab.example.com:22", Args: []string{"-J", "gate", "--", "hostname"}}
	got := resolve(t, r)
	if got["hostname"] != "lab.example.com" || got["port"] != "22" {
		t.Fatalf("destination changed to %s:%s", got["hostname"], got["port"])
	}
}

func TestLiteralThroughJumpOutsideInclude(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	f := config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1", Port: 2222}}}
	if err := config.SaveHosts("global", &f); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Host lab.*\n  Include "+paths.GeneratedSSHConfig()+"\n")
	r := Request{Tenant: "global", Target: "db.example.com:22", Args: []string{"-J", "gate", "--", "hostname"}}
	s, err := Prepare(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := hopAddress(t, s, "global.gate"); got != "192.0.2.1:2222" {
		t.Fatalf("jump resolved to %s", got)
	}
}

func TestLiteralConflictsWithInheritedJump(t *testing.T) {
	setup(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "outer", Host: "192.0.2.1"},
		{Name: "gate", Host: "192.0.2.2", Jump: "outer"},
	}}
	if err := config.SaveHosts("ops", &f); err != nil {
		t.Fatal(err)
	}
	for _, jumps := range []string{"ops.gate", "ops.gate,192.0.2.3"} {
		r := Request{Tenant: "global", Target: "user@ops.outer", Args: []string{"-J", jumps, "--", "hostname"}}
		const conflict = "address ops.outer conflicts with a route alias"
		if _, err := Prepare(r); err == nil || err.Error() != conflict {
			t.Errorf("prepare via %s: %v", jumps, err)
		}
		if _, err := Preview(r, Selection{}, false); err == nil || !strings.Contains(err.Error(), conflict) {
			t.Errorf("preview via %s: %v", jumps, err)
		}
	}
}
