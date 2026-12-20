package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func emptyTenantSetup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	marker := filepath.Join(dir, "marker")
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho ran >> '"+marker+"'\necho \"$*\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	ssh, scp := app.SSHProg, app.SCPProg
	app.SSHProg, app.SCPProg = prog, prog
	t.Cleanup(func() { app.SSHProg, app.SCPProg = ssh, scp })
	for tenant, addr := range map[string]string{"lab": "192.0.2.11", "alt": "198.51.100.21"} {
		f := config.HostsFile{Hosts: []config.Host{{Name: "web1", Host: addr, Groups: []string{"web"}}}}
		if err := config.SaveHosts(tenant, &f); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	return marker
}

func TestEmptyTenantRejected(t *testing.T) {
	marker := emptyTenantSetup(t)
	modes := []struct {
		pre, post []string
	}{
		{nil, []string{"web1", "--", "hostname"}},
		{nil, []string{"web1"}},
		{nil, nil},
		{[]string{"-l"}, nil},
		{[]string{"-l", "--json"}, []string{"web"}},
		{[]string{"run"}, []string{"--dry-run", "--json", "web1", "--", "hostname"}},
		{[]string{"run"}, []string{"web1", "--", "hostname"}},
		{[]string{"run"}, []string{"--json", "-g", "web", "--", "hostname"}},
		{[]string{"cp"}, []string{"file", "web1:/tmp/"}},
	}
	for _, v := range []string{"", " ", "\t"} {
		forms := [][]string{{"-t", v}, {"--tenant", v}, {"-t=" + v}, {"--tenant=" + v}}
		for _, form := range forms {
			for _, m := range modes {
				args := slices.Concat(m.pre, form, m.post)
				var out, stderr bytes.Buffer
				code := run(args, &out, &stderr)
				if code != exitUsage || out.Len() != 0 || !strings.Contains(stderr.String(), "bad value") {
					t.Errorf("sx %q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
				}
				if _, err := os.Stat(marker); err == nil {
					t.Fatalf("sx %q ran ssh", args)
				}
			}
		}
	}
}

func TestOmittedTenantIsCurrent(t *testing.T) {
	emptyTenantSetup(t)
	for _, c := range []struct {
		flags  []string
		tenant string
		addr   string
	}{
		{nil, "lab", "192.0.2.11"},
		{[]string{"-t", "alt"}, "alt", "198.51.100.21"},
		{[]string{"--tenant=alt"}, "alt", "198.51.100.21"},
	} {
		args := slices.Concat([]string{"run"}, c.flags, []string{"--dry-run", "--json", "web1", "--", "hostname"})
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != 0 {
			t.Fatalf("sx %q: exit %d, %s", args, code, stderr.String())
		}
		var got struct {
			Tenant string      `json:"tenant"`
			Hosts  []app.Route `json:"hosts"`
		}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Tenant != c.tenant || len(got.Hosts) != 1 || got.Hosts[0].Host != c.addr {
			t.Errorf("sx %q: %s %v", args, out.String(), err)
		}
	}
}

func TestSSHTAfterTarget(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, args := range [][]string{
		{"web1", "-t", "--", "hostname"},
		{"run", "web1", "-t", "--", "hostname"},
	} {
		os.Remove(marker)
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != 0 {
			t.Fatalf("sx %q: exit %d, %s", args, code, stderr.String())
		}
		fields := strings.Fields(out.String())
		if !slices.Contains(fields, "-t") || !slices.Contains(fields, "hostname") {
			t.Errorf("sx %q: ssh got %q", args, out.String())
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("sx %q did not run ssh", args)
		}
	}
}
