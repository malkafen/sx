package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func copyInventory(t *testing.T, policy *config.Policy) {
	t.Helper()
	snapshotSetup(t, "#!/bin/sh\ntouch \"$HOME/called\"\nexit 255\n")
	runScriptInput(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web2", Host: "192.0.2.12", Jump: "gateway", Groups: []string{"web", "blue"}},
		{Name: "web1", Host: "192.0.2.11", Groups: []string{"web"}},
		{Name: "gateway", Host: "192.0.2.1", Auth: "password"},
	}, Policy: policy}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(paths.Home(), "called")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected ssh invocation: %v", err)
		}
	})
}

func TestCopyPreview(t *testing.T) {
	copyInventory(t, nil)
	for _, tc := range []struct {
		args, direction, source, target, names string
	}{
		{"--atomic config web1:/etc/example", "upload", "config", "/etc/example", "web1"},
		{"web2:/remote ./local", "download", "/remote", "./local", "web2"},
		{"-g web --exclude blue config :/etc/", "upload", "config", "/etc/", "web1"},
		{"--hosts web2,web1,web2 config /tmp/file", "upload", "config", "/tmp/file", "web1,web2"},
		{"--regex web. --and blue config /tmp/file", "upload", "config", "/tmp/file", "web2"},
	} {
		var out, stderr bytes.Buffer
		args := strings.Fields("-t lab --dry-run --json --backup --verify " + tc.args)
		if code := cpSub(args, &out, &stderr); code != 0 {
			t.Fatalf("%s: exit %d: %s", tc.args, code, stderr.String())
		}
		var p copyPreview
		if err := json.Unmarshal(out.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if p.Direction != tc.direction || p.Source != tc.source || p.Target != tc.target || p.Tenant != "lab" {
			t.Fatalf("%s: %+v", tc.args, p)
		}
		checkCopyRoutes(t, p, tc.names)
	}
	if _, err := os.Stat(paths.GeneratedSSHConfig()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("preview published aliases: %v", err)
	}
}

func checkCopyRoutes(t *testing.T, p copyPreview, want string) {
	t.Helper()
	if !p.Atomic || !p.Backup || !p.Verify || p.Count != len(p.Hosts) {
		t.Fatalf("preview: %+v", p)
	}
	var names []string
	for _, h := range p.Hosts {
		names = append(names, h.Name)
		if h.Name == "web2" && (!h.NeedsVault || len(h.Jumps) != 1) {
			t.Errorf("route: %+v", h)
		}
	}
	if strings.Join(names, ",") != want {
		t.Fatalf("got %v, want %s", names, want)
	}
}

func TestCopyRejectOptions(t *testing.T) {
	copyInventory(t, nil)
	for _, args := range []string{
		"--dry-run --dry-run=false f web1:f",
		"--hosts --dry-run f /tmp/f",
		"-g web --exclude --no-clobber f /tmp/f",
		"--atomic --atomic=false f web1:f",
		"f --dry-run web1:f",
		"--no-clobber --backup f web1:f",
		"--atomic -r f web1:f",
		"--verify one two web1:/tmp/",
		"--json web1:f web1:g",
		"--json f g",
		"--progress web1: .",
		"-g web f web1:/tmp/f",
		"--hosts web1 --regex web. f /tmp/f",
		"-g web -g blue f /tmp/f",
		"--and blue f web1:f",
		"-P 0 -g web f /tmp/f",
		"-P 1 f web1:f",
	} {
		var out, stderr bytes.Buffer
		code := cpSub(strings.Fields("-t lab "+args), &out, &stderr)
		if code != exitUsage || out.Len() != 0 {
			t.Errorf("%s: exit %d, out %s, stderr %s", args, code, out.String(), stderr.String())
		}
	}
}

func TestCopyPrepareFailures(t *testing.T) {
	copyInventory(t, &config.Policy{
		Tenant: &config.Rule{MaxHosts: 1},
		Hosts:  map[string]config.Rule{"web2": {CP: config.CopyDownload, CPPaths: []string{"/logs"}}},
	})
	for _, tc := range []struct {
		args, kind string
		code       int
	}{
		{"--dry-run -g web f /tmp/f", "policy_denied", exitDenied},
		{"--hosts web2,web1 f /tmp/f", "policy_denied", exitDenied},
		{"--atomic f web2:/logs/config", "policy_denied", exitDenied},
		{"--verify web2:/logs/../config .", "policy_denied", exitDenied},
		{"--hosts web1,absent f /tmp/f", "host_not_found", exitNotRun},
		{"--dry-run unknown:/tmp/f .", "host_not_found", exitNotRun},
	} {
		var out, stderr bytes.Buffer
		code := cpSub(strings.Fields("-t lab --json "+tc.args), &out, &stderr)
		if code != tc.code || out.Len() != 0 || !strings.Contains(stderr.String(), tc.kind) {
			t.Errorf("%s: exit %d, out %s, stderr %s", tc.args, code, out.String(), stderr.String())
		}
	}
}

func TestCopyTransportFailure(t *testing.T) {
	for _, tc := range []struct {
		args, shell, kind string
		code              int
	}{
		{"", "echo failure >&2; exit 255", "ssh_error", 255},
		{"-T 200ms", "exec sleep 30", "timeout", 124},
		{"", "exit 0", "copy_failed", 1},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			snapshotSetup(t, "#!/bin/sh\n[ \"$1\" = -G ] && exit 0\n"+tc.shell+"\n")
			saveRoute(t, "192.0.2.1", "192.0.2.12")
			var out bytes.Buffer
			code := cpSub(strings.Fields("-t lab --json "+tc.args+" input web1:/tmp/dest"), &out, io.Discard)
			var results []copyResult
			if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results) != 1 {
				t.Fatalf("%v: %s", err, out.String())
			}
			r := results[0]
			if code != tc.code || r.Exit != code || r.ErrorKind != tc.kind || r.Committed {
				t.Errorf("exit %d: %+v", code, r)
			}
		})
	}
}

func TestCopyGroupContinuesAfterFailure(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
case "$*" in
    *lab.web1*) echo first >&2; exit 255;;
    *lab.web2*) echo second >&2; exit 255;;
esac
exit 1
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	var out bytes.Buffer
	code := cpSub(strings.Fields("-t lab -P 1 -g web --json f /tmp/f"), &out, io.Discard)
	var results []copyResult
	if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results) != 2 || code != 1 {
		t.Fatalf("%v, exit %d: %s", err, code, out.String())
	}
	if results[0].Stderr != "first\n" || results[1].Stderr != "second\n" {
		t.Fatalf("%+v", results)
	}
	if files := snapshotFiles(t); len(files) != 0 {
		t.Errorf("left snapshots: %v", files)
	}
}

func TestCopyStagingPolicy(t *testing.T) {
	copyInventory(t, &config.Policy{Tenant: &config.Rule{CP: config.CopyUpload, CPPaths: []string{"/config"}}})
	for _, tc := range []struct {
		target string
		code   int
	}{
		{"/config", exitDenied},
		{"/config/", 0},
		{"/config/file", 0},
		{"/config/../file", exitDenied},
	} {
		args := strings.Fields("-t lab --atomic --dry-run --backup f web1:" + tc.target)
		if code := cpSub(args, io.Discard, io.Discard); code != tc.code {
			t.Errorf("%s: exit %d, want %d", tc.target, code, tc.code)
		}
	}
}
