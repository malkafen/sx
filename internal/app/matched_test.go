package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestMatchedAddressKeepsDestination(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	include := "Include " + paths.GeneratedSSHConfig() + "\n"
	for _, tc := range []struct{ config, name, target string }{
		{"", "web", "deploy@192.0.2.1:2222"},
		{include, "web", "deploy@192.0.2.1:2222"},
		{include, "192.0.2.1", "192.0.2.1"},
	} {
		writeFile(t, paths.UserSSHConfig(), tc.config)
		h := config.Host{Name: tc.name, Host: "192.0.2.1", User: "deploy", Port: 2222}
		if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{h}}); err != nil {
			t.Fatal(err)
		}
		s, err := Prepare(Request{Tenant: "lab", Target: tc.target})
		if err != nil {
			t.Fatal(err)
		}
		h.Host = "192.0.2.2"
		if err := UpdateHost("lab", *hosts(t).Find(tc.name), h); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		if code, err := s.Run(t.Context(), nil, &out, &stderr, false); err != nil || code != 0 {
			t.Fatalf("%d: %v %s", code, err, stderr.String())
		}
		if !strings.Contains(out.String(), "\nhostname 192.0.2.1\n") {
			t.Errorf("%s followed a changed alias", tc.target)
		}
		noPrivateConfig(t)
	}
}

func TestMatchedJumpKeepsAddressOnStart(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	writeFile(t, paths.UserSSHConfig(), "Include "+paths.GeneratedSSHConfig()+"\n")
	t.Setenv("RESOLVE_SSH", SSHProg)
	t.Setenv("SSH_RESULT", filepath.Join(t.TempDir(), "result"))
	SSHProg = filepath.Join(t.TempDir(), "ssh")
	writeFile(t, SSHProg, `#!/bin/sh
case " $* " in *" -G "*) exec "$RESOLVE_SSH" "$@" ;; esac
"$RESOLVE_SSH" "$@" | grep -E '^(hostname|proxyjump) ' > "$SSH_RESULT"
if [ "$1" = -F ]; then set -- -F "$2"; else set --; fi
"$RESOLVE_SSH" "$@" "$SSH_JUMP" | grep '^hostname ' >> "$SSH_RESULT"
`)
	if err := os.Chmod(SSHProg, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ target, host, name, jump string }{
		{"web", "192.0.2.2", "gate", "deploy@192.0.2.1"},
		{"user@db.example", "db.example", "gate", "deploy@192.0.2.1"},
		{"web", "192.0.2.2", "192.0.2.1", "192.0.2.1"},
	} {
		alias := config.Alias("lab", tc.name)
		t.Setenv("SSH_JUMP", alias)
		gate := config.Host{Name: tc.name, User: "deploy", Host: "192.0.2.1"}
		f := config.HostsFile{Hosts: []config.Host{gate, {Name: "web", Host: "192.0.2.2"}, {Name: "db.example", Host: "192.0.2.9"}}}
		if err := config.SaveHosts("lab", &f); err != nil {
			t.Fatal(err)
		}
		s, err := Prepare(Request{Tenant: "lab", Target: tc.target, Args: []string{"-J", tc.jump}})
		if err != nil {
			t.Fatal(err)
		}
		if tc.target == "user@db.example" && s.PreparedAddress() != tc.target {
			t.Error("lost the literal target of a matched jump")
		}
		gate.Host = "192.0.2.3"
		if err := UpdateHost("lab", *hosts(t).Find(tc.name), gate); err != nil {
			t.Fatal(err)
		}
		if err := s.Start(24, 80); err != nil {
			t.Fatal(err)
		}
		if r := s.Finish(); r.Err != nil || r.Code != 0 {
			t.Fatalf("exit %d: %v", r.Code, r.Err)
		}
		got, err := os.ReadFile(os.Getenv("SSH_RESULT"))
		if err != nil || string(got) != "hostname "+tc.host+"\nproxyjump "+alias+"\nhostname 192.0.2.1\n" {
			t.Errorf("%s: %q, %v", tc.target, got, err)
		}
		noPrivateConfig(t)
	}
}

func TestMatchedJumpCheckedWhenSaving(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*config.Host)
		save bool
	}{
		{"address", func(h *config.Host) { h.Host = "192.0.2.3" }, false},
		{"user", func(h *config.Host) { h.User = "user" }, false},
		{"port", func(h *config.Host) { h.Port = 2222 }, false},
		{"route", func(h *config.Host) { h.Jump = "edge" }, false},
		{"note", func(h *config.Host) { h.Note = "edited" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			gate := config.Host{Name: "gate", Host: "192.0.2.1", User: "deploy"}
			if err := AddHost("lab", gate); err != nil {
				t.Fatal(err)
			}
			e.onStart = func(s *Session) {
				if ev := nextEvent(t, s); !ev.Authed {
					t.Fatal("expected login")
				}
				tc.edit(&gate)
				if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{gate, {Name: "edge", Host: "192.0.2.4"}}}); err != nil {
					t.Fatal(err)
				}
				name, err := s.SaveAddress()
				if (name != "") != tc.save || (err == nil) != tc.save {
					t.Errorf("SaveAddress: %q, %v", name, err)
				}
			}
			r := Request{Tenant: "lab", Target: "user@192.0.2.2", Args: []string{"-J", "deploy@192.0.2.1"}}
			_, result := e.connectReq("key", r)
			web := hosts(t).Find("192.0.2.2")
			if !result.Authed || result.Saved != tc.save || (result.Err == nil) != tc.save ||
				(web != nil) != tc.save || web != nil && web.Jump != "gate" {
				t.Errorf("unexpected save on exit: %v", result.Err)
			}
		})
	}
}
