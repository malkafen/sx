package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestRootEarlyExit(t *testing.T) {
	marker := emptyTenantSetup(t)
	if err := os.Rename(paths.TenantDir("lab"), paths.TenantDir("default")); err != nil {
		t.Fatal(err)
	}
	if !config.NeedsDefaultMigration() {
		t.Fatal("expected a legacy tenant")
	}
	for _, tc := range []struct {
		args     []string
		code     int
		out, err string
	}{
		{[]string{"-v", "--help"}, 0, usage, ""},
		{[]string{"-v", "-Z"}, exitUsage, "", "sx: unknown option -Z\n" + synopsis(usage)},
		{[]string{"--version", "--preset", "vpn", "--json"}, 0, "sx " + installedVersion() + "\n", ""},
		{[]string{"--preset", "vpn", "--json"}, exitUsage, "", "sx: --preset needs a target\n"},
		{[]string{"--preset", "vpn", "-l", "-n", "alias", "web"}, exitUsage, "", "sx: --preset needs a target\n"},
		{[]string{"-l", "-n", "alias"}, exitUsage, "", "sx: -n and -g are not for -l\n"},
		{[]string{"-l", "-g", "bad!"}, exitUsage, "", "sx: -n and -g are not for -l\n"},
		{[]string{"--json", "web", "--"}, exitUsage, "", "sx: --json goes with -l\n"},
		{[]string{"-g", "bad!", "web", "--json", "--"}, exitUsage, "", "sx: --json goes before the target in sx run\n"},
		{[]string{"-g", "bad!", "web", "--"}, exitUsage, "", "sx: a command is needed after --\n"},
		{[]string{"-g", "bad!", "web", "--", " "}, exitUsage, "", "sx: the command is empty\n"},
		{[]string{"-g", "bad!", "web", "--", "true"}, exitNotRun, "", "sx: -n, -f and -g are for the host list, not with a command\n"},
	} {
		var out, stderr bytes.Buffer
		code := run(tc.args, &out, &stderr)
		if code != tc.code || out.String() != tc.out || stderr.String() != tc.err {
			t.Errorf("sx %q: exit %d, stdout %q, stderr %q", tc.args, code, out.String(), stderr.String())
		}
		if !config.NeedsDefaultMigration() {
			t.Fatalf("sx %q migrated the tenant", tc.args)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected SSH marker: %v", err)
	}
}

func TestRootListQuery(t *testing.T) {
	marker := emptyTenantSetup(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"blue", "east"}},
		{Name: "web2", Host: "192.0.2.2", Groups: []string{"east"}},
		{Name: "web3", Host: "192.0.2.3", Groups: []string{"blue"}},
		{Name: "db", Host: "192.0.2.4", Groups: []string{"blue", "east"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	args := []string{"--list", "--json", "--name=", "-g=", "--filter", "'blue", "'web", "'east"}
	var out, stderr bytes.Buffer
	if code := run(args, &out, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var hosts []listedHost
	if err := json.Unmarshal(out.Bytes(), &hosts); err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Name != "web1" {
		t.Fatalf("unexpected matches: %s", out.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected SSH marker: %v", err)
	}
}
