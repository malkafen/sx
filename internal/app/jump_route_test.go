package app

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestPreparedJumpInventoryLocal(t *testing.T) {
	for _, tc := range []struct {
		name, via string
		include   bool
	}{
		{"stored", "", false}, {"named", "gate", true}, {"list", "edge,gate", false}, {"login", "user@lab.gate", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t)
			resolvingSSH(t)
			userConfig := ""
			if tc.include {
				userConfig = "Include " + paths.GeneratedSSHConfig() + "\n"
			}
			writeFile(t, paths.UserSSHConfig(), userConfig)
			gate := config.Host{Name: "gate", Host: "192.0.2.2", User: "deploy"}
			web := config.Host{Name: "web", Host: "192.0.2.3"}
			r := Request{Tenant: "lab", Target: web.Name}
			if tc.via == "" {
				web.Jump = "gate"
			} else {
				r.Args = []string{"-J", tc.via}
			}
			f := &config.HostsFile{Hosts: []config.Host{gate, web, {Name: "edge", Host: "192.0.2.1"}}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			prepare := func() *Session {
				s, err := Prepare(r)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := prepare()
			changed := gate
			changed.Host = "192.0.2.4"
			if err := UpdateHost("lab", gate, changed); err != nil {
				t.Fatal(err)
			}
			check := func(s *Session, want string) {
				t.Helper()
				args, remove, err := s.connectionConfig(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer remove()
				out, err := exec.Command(SSHProg, append(args, "lab.gate")...).Output()
				if err != nil || !strings.Contains(string(out), "hostname "+want+"\n") {
					t.Errorf("wrong gateway, expected %s: %v", want, err)
				}
			}
			check(before, gate.Host)
			check(prepare(), changed.Host)
			noPrivateConfig(t)
		})
	}
}

func TestPreparedJumpInventorySave(t *testing.T) {
	for _, via := range []string{"named", "default", "preset", "removed", "note"} {
		t.Run(via, func(t *testing.T) {
			setup(t)
			gate := config.Host{Name: "gate", Host: "192.0.2.2"}
			f := &config.HostsFile{Hosts: []config.Host{gate}}
			r := Request{Tenant: "lab", Target: "user@192.0.2.3", Name: "web"}
			switch via {
			case "default", "removed":
				f.Defaults.Jump = gate.Name
			case "preset":
				f.Presets = map[string]config.Preset{"vpn": {Jump: gate.Name}}
				r.Preset = "vpn"
			default:
				r.Args = []string{"-J", gate.Name}
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			s, err := Prepare(r)
			if err != nil {
				t.Fatal(err)
			}
			switch via {
			case "removed":
				f.Defaults.Jump = ""
			case "note":
				f.Hosts[0].Note = "changed"
			default:
				f.Hosts[0].Host = "192.0.2.4"
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			name, err := s.SaveAddress()
			saved := hosts(t).Find("web")
			if via == "note" {
				if err != nil || name != "web" || saved == nil {
					t.Fatalf("unrelated edit: %v", err)
				}
			} else if err == nil || name != "" || saved != nil {
				t.Fatal("saved a different gateway")
			}
		})
	}
}

func TestPreparedJumpInventoryLoginChange(t *testing.T) {
	setup(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.2", Auth: "key"}}}
	if err := config.SaveHosts("ops", f); err != nil {
		t.Fatal(err)
	}
	reqs := []Request{{Tenant: "global", Target: "user@192.0.2.4", Args: []string{"-J", "ops.gate"}}}
	if _, err := PinList(reqs, nil); err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Auth = "password"
	if err := config.SaveHosts("ops", f); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(reqs[0]); err == nil || !strings.Contains(err.Error(), "select again") {
		t.Fatalf("changed authentication mode accepted: %v", err)
	}
}

func TestPreparedJumpInventoryAliasSave(t *testing.T) {
	setup(t)
	gate := config.Host{Name: "gate", Host: "192.0.2.1", User: "deploy"}
	if err := AddHost("ops", gate); err != nil {
		t.Fatal(err)
	}
	for _, via := range []string{"ops.gate", "user@ops.gate"} {
		s, err := Prepare(Request{Tenant: "global", Target: "user@192.0.2.2", Name: "web", Args: []string{"-J", via}})
		if err != nil {
			t.Fatal(err)
		}
		if name, err := s.SaveAddress(); name != "" || err == nil || !strings.Contains(err.Error(), "not saved") {
			t.Errorf("saved %q as a literal gateway", via)
		}
	}
	if f, err := config.LoadHosts("global"); err != nil || len(f.Hosts) != 0 {
		t.Error("unexpected local copy of a qualified alias")
	}
}
