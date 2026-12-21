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

func TestHostSelection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "-edge", Host: "192.0.2.5", Groups: []string{"edge"}},
		{Name: "web2", Host: "192.0.2.2", Groups: []string{"prod", "web", "maintenance", "edge"}},
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"prod", "web", "linux"}},
		{Name: "web3", Host: "192.0.2.3", Groups: []string{"web", "linux"}},
		{Name: "db1", Host: "192.0.2.4", Groups: []string{"prod", "linux"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	t.Run("serial execution follows name order", func(t *testing.T) {
		var out, stderr bytes.Buffer
		args := strings.Fields("run -t lab -P 1 --ndjson --hosts web3,web1,web2 -- uptime")
		if code := run(args, &out, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		dec := json.NewDecoder(&out)
		for _, want := range []string{"web1", "web2", "web3"} {
			var result runResult
			if err := dec.Decode(&result); err != nil {
				t.Fatal(err)
			}
			if result.Host != want {
				t.Fatalf("got %q, want %q", result.Host, want)
			}
		}
	})
	var stdout, errOut bytes.Buffer
	if code := run(strings.Fields("-t lab -- -edge -- uptime"), &stdout, &errOut); code != 0 || !strings.Contains(stdout.String(), "on lab.-edge: uptime") {
		t.Fatalf("saved name: exit %d, %s %s", code, stdout.String(), errOut.String())
	}
	for _, c := range []struct {
		flags string
		code  int
		want  string
	}{
		{"-g edge", 0, "-edge web2"},
		{"--hosts=-edge", 0, "-edge"},
		{"-- -edge", 0, "-edge"},
		{"-- -unknown:22", 2, ""},
		{"--hosts web3,web1,web3", 0, "web1 web3"},
		{"-g prod --and web --exclude maintenance", 0, "web1"},
		{"--hosts web1,db1 --and web,linux", 0, "web1"},
		{"--regex web.* --exclude maintenance,prod", 0, "web3"},
		{"--hosts web1,missing", 2, ""},
		{"--hosts web1 --exclude linux", 2, ""},
		{"-g prod --exclude typo", 2, ""},
		{"--hosts web1, --and web", 64, ""},
		{"--and web", 64, ""},
		{"--hosts web1 -g prod", 64, ""},
		{"--regex web.* --hosts web1", 64, ""},
	} {
		for _, mode := range []string{"--json", "--json --dry-run"} {
			var out, stderr bytes.Buffer
			args := strings.Fields("run -t lab " + mode + " " + c.flags + " -- uptime")
			code := run(args, &out, &stderr)
			if code != c.code || code != 0 && out.Len() != 0 {
				t.Fatalf("%v: exit %d, %s %s", args, code, out.String(), stderr.String())
			}
			if code != 0 {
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
