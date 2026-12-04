package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestCommandErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "10.0.1.15"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"-t", "lab", "web", "--", "uptime"}, exitNotRun, `2 hosts match "web": web1, web2`},
		{[]string{"-t", "nosuch", "web1", "--", "uptime"}, exitNotRun, "not found"},
		{[]string{"-t", "lab", "-n", "x", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-g", "prod", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-f", "web", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--name=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--groups=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--filter=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-g", "bad!", "web1"}, exitUsage, `invalid group "bad!"`},
		{[]string{"-t", "lab", "-g", "prod"}, exitUsage, "-g needs a target"},
		{[]string{"-t", "lab", "web1"}, exitUsage, "needs a terminal"},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}

func TestHasCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-p", "2222"}, false},
		{[]string{"--", "uptime"}, true},
		{[]string{"-J", "bastion", "uptime"}, true},
	} {
		if got := hasCommand(c.args); got != c.want {
			t.Errorf("hasCommand(%q) = %v", c.args, got)
		}
	}
}

func TestSSHFlagOrderHint(t *testing.T) {
	for _, c := range []struct {
		args []string
		hint bool
	}{
		{[]string{"-J", "bastion", "user@inner"}, true},
		{[]string{"-p", "22", "example.com"}, true},
		{[]string{"-c", "cipher", "example.com"}, true},
		{[]string{"-Z"}, false},
		{[]string{"-t"}, false},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != exitUsage || strings.Contains(errOut.String(), "ssh options go after the target") != c.hint {
			t.Errorf("sx %v: exit %d, stderr %q", c.args, code, errOut.String())
		}
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []config.Host{
		{Name: "web1", Host: "192.0.2.1", User: "deploy", Port: 2222, Groups: []string{"prod", "web"}},
		{Name: "db1", Host: "192.0.2.2", Jump: "web1", Note: "primary"},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"-t", "lab", "-l"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if s := out.String(); !strings.Contains(s, "NAME") || !strings.Contains(s, "web1  deploy@192.0.2.1:2222  -     prod,web\n") ||
		!strings.Contains(s, "db1   192.0.2.2              web1  -         primary\n") {
		t.Fatalf("table:\n%s", s)
	}
	out.Reset()
	if code := run([]string{"-l", "--json", "-t", "lab", "primary"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got []map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 1 {
		t.Fatalf("json %v: %s", err, out.String())
	}
	if h := got[0]; h["name"] != "db1" || h["tenant"] != "lab" || h["alias"] != "lab.db1" || h["jump"] != "web1" || h["address"] != "192.0.2.2" {
		t.Fatalf("host %v", h)
	}
	out.Reset()
	if code := run([]string{"-l", "--json", "-t", "lab", "nomatch"}, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("no match: exit %d, %q", code, out.String())
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"-l", "-t", "nosuch"}, exitNotRun, `tenant "nosuch" not found`},
		{[]string{"--json", "-t", "lab"}, exitUsage, "--json goes with -l"},
		{[]string{"-l", "-g", "prod"}, exitUsage, "not for -l"},
	} {
		errOut.Reset()
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}
