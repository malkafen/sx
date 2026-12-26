package app

import (
	"os"
	"os/user"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestJumpLoginAuthentication(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	probe, err := os.ReadFile(SSHProg)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(probe), "exec '", `for arg; do
  if [ "$arg" = -F ]; then set -- -G -F "$2" -l deploy lab.gate; break; fi
  shift
done
exec '`, 1)
	if err := os.WriteFile(SSHProg, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	gate := config.Host{Name: "gate", Host: "192.0.2.1", User: "user", Auth: "password"}
	web := config.Host{Name: "web", Host: "192.0.2.2"}
	for _, tc := range []struct {
		jump     string
		override bool
		keys     bool
	}{
		{"deploy@lab.gate", false, true},
		{"lab.gate:2222", false, true},
		{"lab.gate", false, false},
		{"deploy@lab.gate", true, false},
	} {
		if tc.override {
			gate.Options = map[string]string{"PreferredAuthentications": "password"}
		}
		if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{gate, web}}); err != nil {
			t.Fatal(err)
		}
		r := Request{Tenant: "lab", Target: "web", Args: []string{"-J", tc.jump, "--", "true"}}
		got := resolve(t, r)["preferredauthentications"]
		if (!strings.Contains(got, "password") || strings.Contains(got, "publickey")) != tc.keys {
			t.Errorf("%s: got %q, publickey=%v", tc.jump, got, tc.keys)
		}
		noPrivateConfig(t)
	}
}

func TestJumpLoginKeepsDestinationAuthentication(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	gate := config.Host{Name: "gate", Host: "192.0.2.1", User: "user", Auth: "password"}
	local, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if local.Username == "user" {
		gate.User = "deploy"
	}
	if err := AddHost("lab", gate); err != nil {
		t.Fatal(err)
	}
	r := Request{Tenant: "lab", Target: "gate", Args: []string{"-J", local.Username + "@lab.gate", "--", "true"}}
	got := resolve(t, r)["preferredauthentications"]
	if got != "keyboard-interactive,password" {
		t.Fatalf("saved login changed: %q", got)
	}
	noPrivateConfig(t)
}
