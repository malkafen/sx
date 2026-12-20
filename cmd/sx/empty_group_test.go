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

func TestRunRejectsEmptyGroups(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	marker := filepath.Join(dir, "ran")
	prog := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\nfor a in \"$@\"; do [ \"$a\" = -G ] && exit 0; done\necho \"$*\" >> '" + marker + "'\n"
	if err := os.WriteFile(prog, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web"}},
		{Name: "echo", Host: "192.0.2.1", Groups: []string{"web"}},
	}}
	if err := config.SaveHosts("edge", &f); err != nil {
		t.Fatal(err)
	}
	for _, sel := range [][]string{
		{"-g", ""},
		{"--groups="},
		{"--groups", ""},
		{"-g", ","},
		{"-g", " , ,"},
		{"--groups=,,"},
		{"-g", "", "-g", "web"},
		{"-g", "web", "--groups="},
	} {
		for _, mode := range [][]string{nil, {"--json"}, {"--dry-run"}} {
			args := append(append(append([]string{"run", "-t", "edge"}, mode...), sel...), "--", "echo", "hostname")
			var out, stderr bytes.Buffer
			if code := run(args, &out, &stderr); code != exitUsage || out.Len() != 0 {
				t.Errorf("%q: exit %d, stdout %q", args, code, out.String())
			}
			if !strings.Contains(stderr.String(), "-g needs a group name") {
				t.Errorf("%q: stderr %q", args, stderr.String())
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatalf("%q: ssh ran", args)
			}
		}
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"run", "-g", "bad!", "--", "true"}, &out, &stderr); code != exitUsage || !strings.Contains(stderr.String(), `invalid group "bad!": use`) {
		t.Fatalf("invalid name: exit %d, %s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"run", "-t", "edge", "--json", "-g", "web", "--", "echo", "hostname"}, &out, &stderr); code != 0 {
		t.Fatalf("-g web: exit %d, %s", code, stderr.String())
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("-g web did not run ssh")
	}
}
