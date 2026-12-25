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
	"github.com/malkafen/sx/internal/paths"
)

func TestPolicy(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{
		Hosts: []config.Host{
			{Name: "web1", Host: "192.0.2.1", User: "deploy", Groups: []string{"web"}},
			{Name: "web2", Host: "192.0.2.2", Groups: []string{"web"}},
			{Name: "prod1", Host: "192.0.2.3", User: "deploy", Auth: "password", Groups: []string{"web", "prod"}},
			{Name: "db1", Host: "192.0.2.4", Groups: []string{"db"}},
			{Name: "logs", Host: "192.0.2.5"},
			{Name: "Node", Host: "db.example.com"},
			{Name: "node", Host: "192.0.2.6"},
			{Name: "Gate", Host: "192.0.2.7"},
			{Name: "gate", Host: "192.0.2.8"},
			{Name: "Store", Host: "store.example.com"},
			{Name: "store", Host: "STORE.example.com"},
			{Name: "192.0.2.4", Host: "192.0.2.4", User: "user"},
		},
		Policy: &config.Policy{
			Groups: map[string]config.Rule{"prod": {Mode: "readonly", Allow: []string{"uptime", "sh *"}, MaxHosts: 2}},
			Hosts: map[string]config.Rule{
				"db1":   {Mode: "deny"},
				"logs":  {CP: "download", CPPaths: []string{"/var/log"}},
				"Node":  {Mode: "deny"},
				"gate":  {Mode: "deny"},
				"Store": {Mode: "deny"},
			},
		},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	// A vault that cannot be opened: a denial must come before it is needed.
	if err := os.WriteFile(paths.VaultFile(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(dir, "calls")
	for _, prog := range []string{"ssh", "scp"} {
		body := "#!/bin/sh\nfor arg in \"$@\"; do [ \"$arg\" = -G ] && exit 0; done\necho " + prog + " >> '" + calls + "'\n"
		if err := os.WriteFile(filepath.Join(dir, prog), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldSSH, oldSCP, oldIn := app.SSHProg, app.SCPProg, os.Stdin
	app.SSHProg, app.SCPProg = filepath.Join(dir, "ssh"), filepath.Join(dir, "scp")
	t.Cleanup(func() { app.SSHProg, app.SCPProg, os.Stdin = oldSSH, oldSCP, oldIn })
	script := filepath.Join(dir, "script")
	if err := os.WriteFile(script, []byte("uptime\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args string
		code int
		err  string
	}{
		{"-t lab web1 -- reboot", 0, ""},
		{"-t lab db1 -- uptime", exitDenied, "sx: db1: denied by policy: db1 deny\n"},
		{"-t lab db1 uptime", exitDenied, "db1 deny"},
		{"-t lab prod1 -- reboot", exitDenied, "sx: prod1: denied by policy: prod readonly\n"},
		{"-t lab prod1 -- uptime; reboot", exitDenied, "prod readonly, no shell syntax"},
		{"-t lab prod1 -- uptime", exitNotRun, "master password"},
		{"-t lab deploy@192.0.2.4 -- uptime", exitDenied, "deploy@192.0.2.4: denied by policy: db1 deny"},
		{"-t lab deploy@192.0.2.4:2222 -- uptime", 0, ""},
		{"-t lab web1 -J db1 -- uptime", 0, ""},
		{"run -t lab web1 -- reboot", 0, ""},
		{"run -t lab db1 -- uptime", exitDenied, "db1 deny"},
		{"run -t lab db1 -l deploy -- uptime", exitDenied, "db1 deny"},
		{"run -t lab 192.0.2.4 -- reboot", exitDenied, "sx: 192.0.2.4: denied by policy: db1 deny\n"},
		{"run -t lab deploy@db1 -- reboot", exitDenied, "sx: deploy@db1: denied by policy: db1 deny\n"},
		{"run -t lab deploy@DB1:2222 -- reboot", exitDenied, "db1 deny"},
		{"run -t lab deploy@lab.db1 -- reboot", exitDenied, "db1 deny"},
		{"run -t lab user@lab.node -- uptime", 0, ""},
		{"run -t lab user@node:2222 -- uptime", 0, ""},
		{"run -t lab --dry-run user@lab.Node -- uptime", exitDenied, "Node deny"},
		{"run -t lab user@NODE -- uptime", exitDenied, "Node deny"},
		{"run -t lab user@lab.NODE -- uptime", exitDenied, "Node deny"},
		{"run -t lab DB.example.com:22 -l user -- uptime", exitDenied, "Node deny"},
		{"run -t lab user@lab.Gate -- uptime", exitDenied, "gate deny"},
		{"run -t lab user@Gate -- uptime", exitDenied, "gate deny"},
		{"run -t lab user@lab.store -- uptime", exitDenied, "Store deny"},
		{"run -t lab deploy@prod1 -- reboot", exitDenied, "prod readonly"},
		{"run -t lab deploy@web1 -- reboot", 0, ""},
		{"cp -t lab a 192.0.2.4:/tmp/", exitDenied, "db1 deny"},
		{"run -t lab --json db1 -- uptime", exitDenied, `"error_kind":"policy_denied"`},
		{"run -t lab --tail 1 db1 -- uptime", exitDenied, "db1 deny"},
		{"run -t lab -g web,db -- uptime", exitDenied, "db1 deny"},
		{"run -t lab -g web -- uptime", exitDenied, "prod max_hosts 2"},
		{"run -t lab --hosts web1,prod1 -- reboot", exitDenied, "prod readonly"},
		{"run -t lab --hosts web1,prod1 -- uptime", exitNotRun, "master password"},
		{"run -t lab --hosts prod1 -- -- uptime", exitDenied, "prod readonly"},
		{"run -t lab --dry-run -g prod -- -- uptime", exitDenied, "prod readonly"},
		{"run -t lab --regex web. -- reboot", 0, ""},
		{"run -t lab --script - prod1", exitDenied, "prod readonly, no scripts"},
		{"run -t lab --script - -g prod", exitDenied, "prod readonly, no scripts"},
		{"run -t lab --script - -g web --exclude prod", 0, ""},
		{"run -t lab --dry-run db1 -- uptime", exitDenied, "db1 deny"},
		{"run -t lab --dry-run -g prod -- reboot", exitDenied, "prod readonly"},
		{"run -t lab --dry-run --script - -g prod", exitDenied, "no scripts"},
		{"cp -t lab a web1:/tmp/", 0, ""},
		{"cp -t lab a db1:/tmp/", exitDenied, "db1 deny"},
		{"cp -t lab prod1:/etc/hosts .", exitDenied, "prod cp none"},
		{"cp -t lab logs:/var/log/syslog .", 0, ""},
		{"cp -t lab logs:/var/log/a logs:/var/log/b\nc .", exitDenied, "logs cp, no spaces or shell syntax"},
		{"cp -t lab logs:/var/log/syslog logs:/etc/shadow .", exitDenied, "logs cp_paths"},
		{"cp -t lab a logs:/var/log/", exitDenied, "logs cp download"},
		{"cp -t lab logs:/var/log/a logs:/var/log/b", exitDenied, "logs cp download"},
	} {
		os.Remove(calls)
		in, err := os.Open(script)
		if err != nil {
			t.Fatal(err)
		}
		os.Stdin = in
		var out, stderr bytes.Buffer
		code := run(strings.Split(c.args, " "), &out, &stderr)
		in.Close()
		if code != c.code || !strings.Contains(stderr.String(), c.err) {
			t.Errorf("sx %s: exit %d, stderr %q; want %d, %q", c.args, code, stderr.String(), c.code, c.err)
		}
		if _, err := os.Stat(calls); (err == nil) != (c.code == 0) {
			t.Errorf("sx %s: started: %t", c.args, err == nil)
		}
	}

	var out, stderr bytes.Buffer
	if code := run([]string{"-l", "--json", "-t", "lab"}, &out, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	var hosts []listedHost
	if err := json.Unmarshal(out.Bytes(), &hosts); err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		switch h.Name {
		case "prod1":
			if len(h.Policy) != 1 || h.Policy[0].Level != "group" || h.Policy[0].Name != "prod" || h.Policy[0].CP != "none" || h.Policy[0].MaxHosts != 2 {
				t.Errorf("prod1: %+v", h.Policy)
			}
		case "web1":
			if h.Policy != nil {
				t.Errorf("web1: %+v", h.Policy)
			}
		}
	}

	os.Remove(calls)
	for rule, want := range map[string]string{
		"mode: denied":                       `invalid mode "denied"`,
		"cp: download, cp_paths: [null]":     "cp_paths",
		"deny: [reboot, null]":               "deny",
		"mode: readonly, allow: [uptime, ~]": "allow",
	} {
		data := "version: 1\nhosts: [{name: web1, host: 192.0.2.1, groups: [web]}]\npolicy: {tenant: {" + rule + "}}\n"
		if err := os.WriteFile(paths.HostsFile("lab"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range []string{
			"-l -t lab", "-t lab web1 -- uptime", "run -t lab -g web -- uptime",
			"run -t lab --dry-run web1 -- uptime", "cp -t lab web1:/etc/hostname .",
		} {
			out.Reset()
			stderr.Reset()
			code := run(strings.Fields(args), &out, &stderr)
			if code != exitNotRun || out.Len() != 0 || !strings.Contains(stderr.String(), want) || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("%s: sx %s: exit %d, stdout %q, stderr %q", rule, args, code, out.String(), stderr.String())
			}
		}
	}
	if _, err := os.Stat(calls); err == nil {
		t.Error("ssh or scp started with an invalid policy")
	}
}
