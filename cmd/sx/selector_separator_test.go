package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func rejectSeparatorValue(t *testing.T, args string) {
	t.Helper()
	want := "sx run: use option=-- for a literal value\n" + synopsis(runUsage)
	if got := checkRunSub(t, args, exitUsage, want); got != "" {
		t.Errorf("%s: unexpected output %q", args, got)
	}
}

func TestRunSelectorConsumesSeparator(t *testing.T) {
	marker := emptyTenantSetup(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web", "--"}},
		{Name: "--", Host: "192.0.2.2"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	for _, flags := range []string{"", "--json", "--dry-run", "--dry-run --json"} {
		for _, sel := range []string{"--hosts web1 --hosts", "--regex", "-g web --and", "-g", "--groups", "-hosts"} {
			rejectSeparatorValue(t, flags+" "+sel+" -- uptime")
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("unexpected SSH invocation: %v", err)
	}
	for _, tc := range []struct{ selector, name, host string }{
		{"--hosts=--", "--", "192.0.2.2"}, {"--regex=--", "--", "192.0.2.2"},
		{"-g=--", "web1", "192.0.2.1"}, {"-g web --and=--", "web1", "192.0.2.1"},
	} {
		out := checkRunSub(t, "--dry-run --json "+tc.selector+" -- uptime", 0, "")
		var plan struct{ Hosts []struct{ Name, Host string } }
		if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.Hosts) != 1 || plan.Hosts[0].Name != tc.name || plan.Hosts[0].Host != tc.host {
			t.Errorf("%s: unexpected preview %s", tc.selector, out)
		}
	}
}

func TestSeparatorAfterOptionValue(t *testing.T) {
	emptyTenantSetup(t)
	for _, args := range []string{
		"-g -- --json uptime", "--hosts web1 --preset -- uptime", "--regex -- --dry-run uptime",
		"--hosts -- -- uptime", "--script - --hosts web1 --preset --", "-g web -exclude -- uptime",
	} {
		rejectSeparatorValue(t, args)
	}
	for _, args := range []string{"--preset -- web1 -- uptime", "-t -- web1 -- uptime", "--script - -t -- web1", "--hosts web1 --preset -- -- uptime"} {
		var out, diag bytes.Buffer
		if o, code := parseRun(strings.Fields(args), &out, &diag); code != 0 || o == nil {
			t.Errorf("%s: %d, %s", args, code, diag.String())
		}
	}
}
