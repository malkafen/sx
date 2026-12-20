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

func TestUnknownSelectionGroups(t *testing.T) {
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
	for _, c := range []struct {
		flags string
		code  int
		want  string
	}{
		{"-g web,blue", 0, "web1 web2"},
		{"-g blue,red", 0, "web1 web2"},
		{"-g web --and blue", 0, "web1"},
		{"--hosts web1,web2 --and web,red", 0, "web2"},
		{"-g web --exclude blue", 0, "web2"},
		{"-g blue --and red", 2, "no hosts match the filters in tenant lab"},
		{"-g nosuch", 2, "no hosts in the groups nosuch of tenant lab"},
		{"-g web,typo", 2, "no hosts in the groups typo of tenant lab"},
		{"-g typo,web,oops", 2, "no hosts in the groups typo, oops of tenant lab"},
		{"-g web --and typo", 2, `unknown required group "typo" in tenant lab`},
		{"--hosts web1 --and web,typo", 2, `unknown required group "typo" in tenant lab`},
		{"--regex web.* --and typo", 2, `unknown required group "typo" in tenant lab`},
		{"-g web --exclude typo", 2, `unknown excluded group "typo" in tenant lab`},
	} {
		for _, mode := range []string{"--json", "--json --dry-run"} {
			os.Remove(calls)
			var out, stderr bytes.Buffer
			args := strings.Fields("run -t lab " + mode + " " + c.flags + " -- uptime")
			code := run(args, &out, &stderr)
			if code != c.code {
				t.Fatalf("%v: exit %d, %s %s", args, code, out.String(), stderr.String())
			}
			if code != 0 {
				if out.Len() != 0 || !strings.Contains(strings.ReplaceAll(stderr.String(), `\"`, `"`), c.want) {
					t.Errorf("%v: stdout %q, stderr %q; want %q", args, out.String(), stderr.String(), c.want)
				}
				if _, err := os.Stat(calls); err == nil {
					t.Errorf("%v: ssh started", args)
				}
				continue
			}
			var got []string
			if strings.Contains(mode, "dry-run") {
				var plan struct{ Hosts []app.Route }
				if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
					t.Fatal(err)
				}
				for _, h := range plan.Hosts {
					got = append(got, h.Name)
				}
			} else {
				var results []runResult
				if err := json.Unmarshal(out.Bytes(), &results); err != nil {
					t.Fatal(err)
				}
				for _, r := range results {
					got = append(got, r.Host)
				}
			}
			if strings.Join(got, " ") != c.want {
				t.Errorf("%v: got %v, want %s", args, got, c.want)
			}
		}
	}
}
