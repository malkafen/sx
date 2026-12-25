package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestScriptTenantValidation(t *testing.T) {
	dir := t.TempDir()
	old := os.Stdin
	defer func() { os.Stdin = old }()
	for _, tc := range []struct {
		tenant, input, message string
		code                   int
	}{
		{"Bad", "echo ok", "invalid tenant name", exitUsage},
		{"missing", "echo ok", "tenant_not_found", exitNotRun},
		{"global", "", "script_error", exitNotRun},
	} {
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, tc.tenant))
		in, err := os.CreateTemp(dir, "script")
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if _, err := in.WriteAt([]byte(tc.input), 0); err != nil {
			t.Fatal(err)
		}
		os.Stdin = in
		var out, stderr bytes.Buffer
		code := runSub([]string{"-t", tc.tenant, "--script", "-", "--json", "web1"}, &out, &stderr)
		if code != tc.code || out.Len() != 0 || !strings.Contains(stderr.String(), tc.message) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.tenant, code, out.String(), stderr.String())
		}
		if pos, err := in.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
			t.Errorf("%s: stdin offset %d, %v", tc.tenant, pos, err)
		}
		if _, err := os.Stat(paths.TenantsDir()); !os.IsNotExist(err) {
			t.Fatalf("%s: unexpected tenants directory: %v", tc.tenant, err)
		}
		if tc.tenant == "missing" {
			if _, err := os.Stat(paths.GeneratedSSHConfig()); err != nil {
				t.Errorf("missing tenant did not refresh aliases: %v", err)
			}
		} else if _, err := os.Stat(os.Getenv("XDG_CONFIG_HOME")); !os.IsNotExist(err) {
			t.Errorf("%s: unexpected config directory: %v", tc.tenant, err)
		}
	}
}

func TestRunScript(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "a", Host: "192.0.2.1", Groups: []string{"web"}},
		{Name: "b", Host: "192.0.2.2", Groups: []string{"web"}},
		{Name: "-edge", Host: "192.0.2.3"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
while [ "$1" != -- ]; do shift; done
shift 2
[ "$*" = "sh -s" ] || exit 90
exec "$@"
`), 0755); err != nil {
		t.Fatal(err)
	}
	oldSSH, oldIn := app.SSHProg, os.Stdin
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg, os.Stdin = oldSSH, oldIn })
	check := func(args, input string, want int) string {
		t.Helper()
		file, err := os.CreateTemp(dir, "input")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(input); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		os.Stdin = file
		var out, stderr bytes.Buffer
		if code := run(strings.Fields("run -t lab "+args), &out, &stderr); code != want {
			t.Fatalf("%s: exit %d %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	const script = "x='hello world'\necho \"$x\"\nexit 7\n"
	for _, flags := range []string{"-g web", "--hosts a,b -P 1", "--regex a|b"} {
		data := check(flags+" --json --script -", script, 1)
		var rs []runResult
		if err := json.Unmarshal([]byte(data), &rs); err != nil || len(rs) != 2 {
			t.Fatal(data, err)
		}
		for _, r := range rs {
			if r.Exit != 7 || r.Stdout != "hello world\n" {
				t.Fatal(r)
			}
		}
	}
	for _, target := range []string{"a", "-- -edge"} {
		if got := check("--script - "+target, script, 7); got != "hello world\n" {
			t.Fatal(got)
		}
		check("--dry-run --script - "+target, "", 0)
	}
	if got := check("--script=- -g web", script, 1); !strings.Contains(got, "a | hello world") || !strings.Contains(got, "b | hello world") {
		t.Fatal(got)
	}
	check("--script - a", "", exitNotRun)
	check("--script - a", strings.Repeat(" ", 8<<20+1), exitNotRun)
	for _, args := range []string{
		"--script -", "--script - --script - a", "--script file a", "--script - a -- x",
		"--script - --", "--script - -- -edge -- x", "--script - -- -edge -p 22",
		"--script - -g web --", "--script - -g web -- x", "--script - -g web a",
	} {
		check(args, script, exitUsage)
	}
}
