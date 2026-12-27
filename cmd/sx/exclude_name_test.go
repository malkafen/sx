package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func excludeHostSetup(t *testing.T) string {
	t.Helper()
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
echo ran >> "$HOME/calls"
echo "$*"
`)

	if err := config.SetCurrentTenant("lab"); err != nil {
		t.Fatal(err)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "--exclude", Host: "192.0.2.3"},
		{Name: "web1", Host: "192.0.2.4"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(os.Getenv("HOME"), "calls")
}

func TestRunHostNamedExclude(t *testing.T) {
	for _, sel := range []string{"--hosts --exclude", "--hosts=--exclude", "-hosts --exclude"} {
		t.Run(sel, func(t *testing.T) {
			marker := excludeHostSetup(t)
			preview := checkRunSub(t, "--dry-run "+sel+" -- uptime", 0, "")
			if !strings.Contains(preview, "--exclude") || strings.Contains(preview, "web1") {
				t.Fatalf("wrong preview: %q", preview)
			}
			out := checkRunSub(t, "--dry-run --json "+sel+" -- uptime", 0, "")
			var plan struct{ Hosts []struct{ Name, Host string } }
			if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.Hosts) != 1 || plan.Hosts[0].Name != "--exclude" || plan.Hosts[0].Host != "192.0.2.3" {
				t.Errorf("wrong JSON preview: %s", out)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("unexpected SSH call during preview: %v", err)
			}
			got := checkRunSub(t, sel+" -- uptime", 0, "")
			if !strings.Contains(got, "--exclude") || strings.Contains(got, "web1") {
				t.Errorf("wrong selection: %q", got)
			}
			if b, err := os.ReadFile(marker); err != nil || string(b) != "ran\n" {
				t.Errorf("unexpected SSH calls: %q, %v", b, err)
			}
		})
	}
}

func TestRunExcludeValueDiagnostic(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, args := range []string{"--hosts web1 --exclude -- uptime", "--hosts --exclude --exclude -- uptime", "--hosts -- --exclude -- uptime"} {
		checkRunSub(t, args, exitUsage, "sx run: use --exclude=-- for a literal group\n"+synopsis(runUsage))
	}
	rejectSeparatorValue(t, "--hosts --exclude -exclude -- uptime")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("unexpected SSH call: %v", err)
	}
}
