package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestDryRunGuard(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web", "--dry-run"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = filepath.Join(dir, "ssh")
	t.Cleanup(func() { app.SSHProg = old })
	if err := os.WriteFile(app.SSHProg, []byte("#!/bin/sh\necho called >> \"$HOME/calls\"\n"+fakeSSH), 0755); err != nil {
		t.Fatal(err)
	}
	check := func(args []string, want int, contains string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := runSub(append([]string{"-t", "lab"}, args...), &out, &stderr)
		if code != want || !strings.Contains(out.String(), contains) || want == exitUsage && out.Len() != 0 {
			t.Fatalf("%q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
		}
	}
	for _, flags := range []string{
		"-g --dry-run -g web", "-t --dry-run -t lab web1", "-g --dry-run", "--hosts --dry-run",
		"--regex --dry-run", "-g web --exclude --dry-run", "-g web --and --dry-run",
		"-g --dry-run --dry-run", "--dry-run -g --dry-run", "-g -dry-run", "--regex --dry-run=true",
		"--dry-run --dry-run=false web1", "--dry-run=0 -dry-run web1",
	} {
		check(strings.Fields(flags+" -- uptime"), exitUsage, "")
	}
	for _, flags := range []string{
		"--dry-run -g web", "--dry-run --dry-run=true --groups=--dry-run",
		"-dry-run=1 web1 -p 2222", "--dry-run --regex=web[0-9]+",
	} {
		check(strings.Fields(flags+" -- uptime"), 0, "1 host(s)")
	}
	if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
		t.Fatalf("unexpected ssh invocation: %v", err)
	}
	check([]string{"--dry-run=false", "--groups=--dry-run", "--", "echo --dry-run"}, 0, "echo --dry-run")
	check([]string{"web1", "-p", "2222", "--", "echo --dry-run=true"}, 0, "echo --dry-run=true")
}
