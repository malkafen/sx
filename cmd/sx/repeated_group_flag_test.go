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
)

func TestRunRejectsRepeatedGroupFlags(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	calls := filepath.Join(dir, "calls")
	prog := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\n" + strings.TrimPrefix(fakeSSH, "#!/bin/sh\n")
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web", "linux", "blue"}},
		{Name: "web2", Host: "192.0.2.2", Groups: []string{"web", "linux", "red"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	for _, sel := range [][]string{
		{"-g", "blue", "-g", "red"},
		{"--groups", "blue", "--groups", "red"},
		{"--groups=blue", "--groups=red"},
		{"-g", "blue", "--groups=red"},
		{"--groups", "blue", "-g", "red"},
		{"-g=blue", "-groups", "red"},
		{"-g", "blue", "-g", "blue"},
		{"-g", "blue,red", "-g", "web"},
		{"-g", "blue", "-g", "red", "-g", "web"},
		{"-g", "blue", "--and", "web", "-g", "red"},
	} {
		for _, mode := range [][]string{nil, {"--json"}, {"--ndjson"}, {"--dry-run"}, {"--dry-run", "--json"}, {"--diff"}} {
			os.Remove(calls)
			args := append(append(append([]string{"run", "-t", "lab"}, mode...), sel...), "--", "echo", "hostname")
			var out, stderr bytes.Buffer
			if code := run(args, &out, &stderr); code != exitUsage || out.Len() != 0 {
				t.Errorf("%q: exit %d, stdout %q", args, code, out.String())
			}
			if !strings.Contains(stderr.String(), "repeated -g: use one comma-separated list") {
				t.Errorf("%q: stderr %q", args, stderr.String())
			}
			if _, err := os.Stat(calls); err == nil {
				t.Errorf("%q: ssh ran", args)
			}
		}
		os.Remove(calls)
		args := append([]string{"run", "-t", "lab", "--script", "-"}, sel...)
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != exitUsage || !strings.Contains(stderr.String(), "repeated -g") {
			t.Errorf("%q: exit %d, stderr %q", args, code, stderr.String())
		}
		if _, err := os.Stat(calls); err == nil {
			t.Errorf("%q: ssh ran", args)
		}
	}
	for _, sel := range []string{"-g blue,red", "--groups=blue,red", "--groups blue,red --and web"} {
		args := strings.Fields("run -t lab --dry-run --json " + sel + " -- hostname")
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != 0 {
			t.Fatalf("%q: exit %d, %s", args, code, stderr.String())
		}
		var got struct{ Hosts []app.Route }
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, h := range got.Hosts {
			names = append(names, h.Name)
		}
		if strings.Join(names, " ") != "web1 web2" {
			t.Errorf("%q: hosts %q", args, names)
		}
	}
}
