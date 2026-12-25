package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestDryRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	f := config.HostsFile{
		Defaults: config.Preset{User: "user"},
		Presets:  map[string]config.Preset{"vpn": {Jump: "gate"}, "farm": {Jump: "inner", User: "deploy"}},
		Hosts: []config.Host{
			{Name: "gate", Host: "192.0.2.1", Auth: "password"},
			{Name: "inner", Host: "192.0.2.2", Preset: "vpn"},
			{Name: "web2", Host: "192.0.2.4", Groups: []string{"web"}},
			{Name: "web1", Host: "192.0.2.3", Preset: "farm", Groups: []string{"web"}},
		},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	check := func(args string) string {
		t.Helper()
		out.Reset()
		stderr.Reset()
		if code := run(strings.Fields("run -t lab --dry-run "+args), &out, &stderr); code != 0 || stderr.Len() != 0 || strings.Contains(out.String(), "uptime") {
			t.Fatalf("%s: exit %d %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	var plan struct {
		Tenant string
		Count  int
		Hosts  []app.Route
	}
	data := check("--json -g web -- uptime")
	if err := json.Unmarshal([]byte(data), &plan); err != nil || plan.Count != 2 || plan.Tenant != "lab" || len(plan.Hosts) != 2 {
		t.Fatal(data, err)
	}
	h := plan.Hosts[0]
	if h.Name != "web1" || h.User != "deploy" || h.Preset != "farm" || !h.NeedsVault || len(h.Jumps) != 2 || h.Jumps[0].Name != "gate" || h.Jumps[1].Preset != "vpn" || plan.Hosts[1].NeedsVault {
		t.Fatal(data)
	}
	if got := check("--preset vpn web2 -l deploy -p 2222 -- uptime"); !strings.Contains(got, "gate user@192.0.2.1:22 -> web2 deploy@192.0.2.4:2222 --preset vpn  vault=true") {
		t.Fatal(got)
	}
	if got := check("user@192.0.2.7 -J user@192.0.2.6:2222 -- uptime"); !strings.Contains(got, "user@192.0.2.6:2222 -> user@192.0.2.7:22") {
		t.Fatal(got)
	}
	if got := check("--ndjson web1 -J none -- uptime"); !strings.Contains(got, `"jumps":[],"needs_vault":false`) {
		t.Fatal(got)
	}
	for _, file := range []string{paths.GeneratedSSHConfig(), paths.HistoryFile("lab")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("unexpected file %s", file)
		}
	}
}

func TestDryRunTenantFailureLeavesAliasesUntouched(t *testing.T) {
	emptyTenantSetup(t)
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []string{"missing", "lab"} {
		t.Run(tenant, func(t *testing.T) {
			path := paths.GeneratedSSHConfig()
			const old = "Host lab.web1\n  HostName 192.0.2.11\n"
			if err := os.WriteFile(path, []byte(old), 0600); err != nil {
				t.Fatal(err)
			}
			var out, stderr bytes.Buffer
			args := []string{"run", "--dry-run", "-t", tenant, "web1", "--", "uptime"}
			if code := run(args, &out, &stderr); code != exitNotRun || out.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != old {
				t.Fatalf("dry run changed ssh_config: %q, %v", data, err)
			}
		})
	}
}

func TestIdentityArgument(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
printf '%s\n' "$@"
`)
	h := config.Host{Name: "web1", Host: "192.0.2.11", User: "user"}
	if err := config.SaveHosts("global", &config.HostsFile{Hosts: []config.Host{h}}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"web1", "user@192.0.2.11"} {
		for _, key := range []string{"/tmp/key dir/id", `~/.ssh/a'b"c`, "%d/.ssh/missing"} {
			for _, prefix := range []string{"", "run", "run --dry-run"} {
				args := append(strings.Fields(prefix), target, "-i", key, "--", "hostname")
				var out, stderr bytes.Buffer
				want := "-i\n" + key + "\n--\n"
				if prefix == "run --dry-run" {
					want = "user@192.0.2.11:22"
				}
				if code := run(args, &out, &stderr); code != 0 || !strings.Contains(out.String(), want) {
					t.Errorf("sx %q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
				}
			}
		}
	}
}

func TestPreviewAddressError(t *testing.T) {
	emptyTenantSetup(t)
	for target, reason := range map[string]string{
		"bad user@192.0.2.11": `invalid user "bad user"`,
		"user@bad host":       `invalid address "bad host"`,
	} {
		var out, stderr bytes.Buffer
		args := []string{"run", "--dry-run", target, "--", "hostname"}
		want := "sx: " + target + ": " + reason + "\n"
		if code := run(args, &out, &stderr); code != exitNotRun || stderr.String() != want {
			t.Errorf("sx %q: exit %d, stderr %q, want %q", args, code, stderr.String(), want)
		}
	}
}

func TestExplicitPortZero(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, addr := range []string{"host:0", "user@host:0", "[2001:db8::1]:0"} {
		for _, prefix := range []string{"", "run ", "run --dry-run "} {
			args := strings.Fields(prefix + addr + " -- hostname")
			var out, stderr bytes.Buffer
			if code := run(args, &out, &stderr); code != 2 || !strings.Contains(stderr.String(), "invalid port") {
				t.Errorf("sx %v: exit %d, stderr %q", args, code, stderr.String())
			}
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("ssh invoked for invalid port")
	}
}

func TestJumpListVault(t *testing.T) {
	marker := emptyTenantSetup(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gate", Host: "192.0.2.1", Auth: "password"},
		{Name: "inner", Host: "192.0.2.2", Jump: "gate"},
		{Name: "web", Host: "192.0.2.3"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	oldIn, oldMaster := os.Stdin, masterEnv
	os.Stdin, masterEnv = input, ""
	t.Cleanup(func() { os.Stdin, masterEnv = oldIn, oldMaster })
	for _, prefix := range []string{"", "run ", "run --json ", "run --ndjson "} {
		var out, stderr bytes.Buffer
		args := strings.Fields(prefix + "web -J lab.inner,192.0.2.4 -- hostname")
		if code := run(args, &out, &stderr); code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "gate: master password needed") || !strings.Contains(stderr.String(), "SX_MASTER") {
			t.Errorf("sx %v: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ssh ran with a locked vault")
	}
}
