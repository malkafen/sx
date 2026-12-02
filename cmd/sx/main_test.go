package main

import (
	"bytes"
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
