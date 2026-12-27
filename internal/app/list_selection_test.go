package app

import (
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestPinAddressWithJump(t *testing.T) {
	setup(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.2"}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	reqs := []Request{{Tenant: "lab", Target: "user@192.0.2.10", Args: []string{"-J", "gate"}}}
	if _, err := PinList(reqs, f); err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host = "192.0.2.3"
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(reqs[0])
	if err != nil {
		t.Fatal(err)
	}
	base, remove, err := s.connectionConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	if len(base) < 2 || base[0] != "-F" {
		t.Fatalf("no private config: %v", base)
	}
	data, err := os.ReadFile(base[1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "HostName 192.0.2.2") || strings.Contains(string(data), "HostName 192.0.2.3") {
		t.Fatal("unverified jump in SSH configuration")
	}
}
