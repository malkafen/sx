package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestPreparedJumpInventory(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("global", &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.3"}}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, target, tenant, gate string
		include, missing           bool
	}{
		{"new parent", "user@ops.outer", "ops", "ops.gate", false, false},
		{"direct include", "user@ops.outer", "ops", "ops.gate", true, false},
		{"missing file", "user@ops.outer", "ops", "ops.gate", false, true},
		{"saved target", "web", "ops", "ops.gate", true, false},
		{"local jump", "user@global.outer", "global", "gate", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			include := ""
			if tc.include {
				include = "Include " + paths.GeneratedSSHConfig() + "\n"
			}
			writeFile(t, paths.UserSSHConfig(), include)
			f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1", Port: 2222}, {Name: "outer", Host: "192.0.2.2"}}}
			if err := config.SaveHosts(tc.tenant, f); err != nil {
				t.Fatal(err)
			}
			s, err := Prepare(Request{Tenant: "global", Target: tc.target, Args: []string{"-J", tc.gate, "--", "hostname"}})
			if err != nil {
				t.Fatal(err)
			}
			if tc.missing {
				err = os.Remove(paths.HostsFile(tc.tenant))
			} else {
				changed := f.Hosts[0]
				changed.Jump = "outer"
				err = UpdateHost(tc.tenant, f.Hosts[0], changed)
			}
			if err != nil {
				t.Fatal(err)
			}
			args, remove, err := s.connectionConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer remove()
			out, err := exec.Command(SSHProg, append(args, config.Alias(tc.tenant, "gate"))...).Output()
			if err != nil {
				t.Fatal(err)
			}
			got := string(out)
			if !strings.Contains(got, "hostname 192.0.2.1\n") || !strings.Contains(got, "port 2222\n") || strings.Contains(got, "proxyjump "+tc.tenant+".outer") {
				t.Fatal("SSH lost the prepared jump or inherited an unchecked parent")
			}
		})
	}
	noPrivateConfig(t)
}

func TestPreparedJumpInventoryFromList(t *testing.T) {
	setup(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1"}}}
	if err := config.SaveHosts("ops", f); err != nil {
		t.Fatal(err)
	}
	reqs := []Request{{Tenant: "global", Target: "user@192.0.2.4", Args: []string{"-J", "ops.gate"}}}
	pinFirstLogin(t, reqs)
	f.Hosts[0].Host = "192.0.2.2"
	if err := config.SaveHosts("ops", f); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(reqs[0]); err == nil || !strings.Contains(err.Error(), "select again") {
		t.Fatalf("changed jump after selection: %v", err)
	}
}

func pinFirstLogin(t *testing.T, reqs []Request) {
	t.Helper()
	if changed, err := PinList(reqs, nil); err == nil || changed != nil {
		t.Fatal("accepted a missing tenant as an empty inventory")
	}
	if err := os.MkdirAll(paths.TenantDir(reqs[0].Tenant), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := PinList(reqs, nil); err != nil {
		t.Fatal(err)
	}
}
