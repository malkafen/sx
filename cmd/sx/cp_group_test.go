package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestCopyHosts(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
for dst do :; done
echo "$dst" >> log
echo private >&2
case "$dst" in *web1:target) exit 5 ;; *web2:target) exit 0 ;; *) exit 7 ;; esac
`)
	t.Chdir(paths.Home())
	check := func(args string, want int) []copyResult {
		t.Helper()
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--json -t lab "+args), &out, &diag)
		var report copyReport
		if json.Unmarshal(out.Bytes(), &report) != nil || code != want || report.Exit != want || diag.Len() != 0 {
			t.Fatalf("%s: %d %s %s", args, code, out.String(), diag.String())
		}
		return report.Hosts
	}
	check("--hosts web1 ssh web2:target", 64)
	check("--hosts web1 web2:file target", 64)
	check("--hosts web1 -r . target", 64)
	check("--hosts web1,missing ssh target", 2)
	check("--hosts web1 missing target", 2)
	args := "--hosts web2,web1 --hosts web2 ssh target"
	if r := check("--dry-run "+args, 0); len(r) != 2 || r[0].Host != "web1" || r[1].Status != "planned" {
		t.Fatalf("preview: %+v", r)
	}
	if _, err := os.Stat("log"); !os.IsNotExist(err) {
		t.Fatal("unexpected transfer")
	}
	r := check(args, 1)
	if len(r) != 2 || r[0].Exit != 5 || r[1].Status != "ok" || r[1].Host != "web2" {
		t.Fatalf("partial: %+v", r)
	}
	checkCopyLimit(t, check, args)
}

func checkCopyLimit(t *testing.T, check func(string, int) []copyResult, args string) {
	t.Helper()
	f, err := config.LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	f.Policy = &config.Policy{Hosts: map[string]config.Rule{"web2": {MaxHosts: 1}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	if r := check(args, 3); len(r) != 2 || r[0].Status != "not_run" || r[1].ErrorKind != "policy_denied" {
		t.Fatalf("policy: %+v", r)
	}
	if data, err := os.ReadFile("log"); err != nil || bytes.Count(data, []byte("\n")) != 2 {
		t.Fatalf("unexpected transfers: %q %v", data, err)
	}
}

func TestCopyTrailingOptions(t *testing.T) {
	setupCopy(t, "#!/bin/sh\ntouch probe\n", "#!/bin/sh\ntouch probe\n")
	t.Chdir(paths.Home())
	for _, args := range []string{
		"--hosts web1,web2 --atomic ssh --json",
		"-g web ssh --json=false",
		"-g web ssh --jsno",
		"--regex web1 ssh -p",
		"web1:file --json",
	} {
		var out, diag bytes.Buffer
		if code := cpSub(strings.Fields("-t lab "+args), &out, &diag); code != exitUsage {
			t.Errorf("%s: %d %s %s", args, code, out.String(), diag.String())
		}
	}
	if _, err := os.Stat("probe"); !os.IsNotExist(err) {
		t.Fatal("started SSH or scp")
	}
	var out, diag bytes.Buffer
	args := strings.Fields("-t lab --dry-run -g web -- ssh --json")
	if code := cpSub(args, &out, &diag); code != 0 || strings.Count(out.String(), "--json") != 2 {
		t.Fatalf("literal option: %d %s %s", code, out.String(), diag.String())
	}
}

func TestCopyGroupRefreshesAliases(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
set -eu
[ "$1" = -F ]
[ "$2" != "$GENERATED" ]
grep -Fq 'HostName 203.0.113.42' "$2"
grep -Fq 'HostName 203.0.113.42' "$GENERATED"
`)
	t.Setenv("GENERATED", paths.GeneratedSSHConfig())
	t.Chdir(paths.Home())
	f, err := config.LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	f.Find("web2").Host = "203.0.113.42"
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ flags, address string }{
		{"--dry-run", "192.0.2.12"},
		{"", "203.0.113.42"},
	} {
		var out, diag bytes.Buffer
		args := strings.Fields("-t lab --hosts web2 " + tc.flags + " ssh target")
		if code := cpSub(args, &out, &diag); code != 0 {
			t.Fatalf("exit %d: %s %s", code, out.String(), diag.String())
		}
		data, err := os.ReadFile(paths.GeneratedSSHConfig())
		if err != nil || !strings.Contains(string(data), "HostName "+tc.address+"\n") {
			t.Fatalf("%q: expected %s in ssh_config: %s (%v)", tc.flags, tc.address, data, err)
		}
	}
}
