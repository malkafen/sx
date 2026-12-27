package app

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestPreparedDirectSave(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change config.Preset
		save   bool
	}{
		{"port", config.Preset{Port: 2222, User: "user"}, false},
		{"jump", config.Preset{Port: 22, User: "user", Jump: "gate"}, false},
		{"user", config.Preset{Port: 22, User: "deploy"}, false},
		{"unchanged", config.Preset{Port: 22, User: "user"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t)
			initial := config.Preset{Port: 22, User: "user"}
			f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.2"}}, Presets: map[string]config.Preset{"vpn": initial}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			reqs := []Request{{Tenant: "lab", Target: "192.0.2.1", Preset: "vpn"}}
			if _, err := PinList(reqs, f); err != nil {
				t.Fatal(err)
			}
			if err := SavePreset("lab", "vpn", &tc.change); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil {
				t.Fatal(err)
			}
			s, err := Prepare(reqs[0])
			if err != nil {
				t.Fatal(err)
			}
			if s.PreparedAddress() != "user@192.0.2.1" {
				t.Error("lost prepared login")
			}
			name, err := s.SaveAddress()
			if tc.save {
				if name == "" || err != nil {
					t.Fatalf("save: %q, %v", name, err)
				}
				if err := SavePreset("lab", "vpn", &config.Preset{Port: 2222}); err != nil {
					t.Fatal(err)
				}
				if s.PreparedAddress() != "user@192.0.2.1" {
					t.Error("lost login after save")
				}
				return
			}
			if name != "" || err == nil || !strings.Contains(err.Error(), "changed") {
				t.Errorf("save: %q, %v", name, err)
			}
			after, err := os.ReadFile(paths.HostsFile("lab"))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("changed inventory")
			}
		})
	}
}

func TestPreparedDirectDefaults(t *testing.T) {
	setup(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.2"}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "user@192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "", &config.Preset{Jump: "gate"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAddress(); err == nil {
		t.Fatal("saved address behind a new gateway")
	}
}

func TestPreparedDirectExplicitPort(t *testing.T) {
	setup(t)
	if err := SavePreset("lab", "", &config.Preset{Port: 22}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "user@192.0.2.1:2200"})
	if err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "", &config.Preset{Port: 2222}); err != nil {
		t.Fatal(err)
	}
	name, err := s.SaveAddress()
	if err != nil || name == "" {
		t.Fatalf("explicit port: %q, %v", name, err)
	}
	f := hosts(t)
	if h := f.Find(name); h == nil || f.ResolveHost(*h).Port != 2200 || s.PreparedAddress() != "user@192.0.2.1:2200" {
		t.Fatal("lost explicit port")
	}
}

func TestPreparedDirectNewMatch(t *testing.T) {
	setup(t)
	gateway := config.Host{Name: "gate", Host: "192.0.2.2"}
	web := config.Host{Name: "web", Host: "192.0.2.1", User: "user", Jump: "gate", Preset: "vpn"}
	f := &config.HostsFile{Hosts: []config.Host{gateway, web}, Presets: map[string]config.Preset{"vpn": {Port: 2222}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	requests := []Request{{Tenant: "lab", Target: "user@192.0.2.1", Groups: []string{"ops"}}}
	if _, err := PinList(requests, f); err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "vpn", &config.Preset{Port: 22}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(requests[0])
	if err != nil {
		t.Fatal(err)
	}
	if name, err := s.SaveAddress(); err == nil || name != "" || s.Host != "" {
		t.Fatal("reused an address behind a gateway")
	}
	if hosts(t).Find("web").InGroup("ops") {
		t.Fatal("group added to a different route")
	}
}

func TestPreparedDirectMultiHopFallback(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "gate", Host: "192.0.2.4"}); err != nil {
		t.Fatal(err)
	}
	r := Request{Tenant: "lab", Target: "user@192.0.2.1", Args: []string{"-J", "192.0.2.2,192.0.2.3"}}
	s, err := Prepare(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "", &config.Preset{Jump: "gate"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(paths.HostsFile("lab"))
	if err != nil {
		t.Fatal(err)
	}
	if name, err := s.SaveAddress(); err == nil || IsWarning(err) || name != "" {
		t.Fatal("saved an address with an unrelated inherited gateway")
	}
	if after, err := os.ReadFile(paths.HostsFile("lab")); err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed inventory")
	}
}
