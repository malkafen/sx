package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestSSHHint(t *testing.T) {
	for msg, want := range map[string]string{
		"Host key verification failed.\r\n":                     "host_key_verification_failed",
		"user@web: Permission denied (publickey).":              "auth_failed",
		"ssh: Could not resolve hostname web: unknown":          "dns_failed",
		"ssh: connect to host web port 22: Operation timed out": "connection_timeout",
		"ssh: connect to host web port 22: Connection refused":  "connection_refused",
		"cat: file: Permission denied":                          "",
		"":                                                      "",
	} {
		if got := sshHint(msg); got != want {
			t.Errorf("%q: got %s, want %s", msg, got, want)
		}
	}
}

func TestRunErrors(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1"},
		{Name: "locked", Host: "192.0.2.2", Auth: "password"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	oldSSH, oldIn, oldMaster := app.SSHProg, os.Stdin, masterEnv
	t.Cleanup(func() { app.SSHProg, os.Stdin, masterEnv = oldSSH, oldIn, oldMaster })
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	os.Stdin, masterEnv = input, ""
	app.SSHProg = filepath.Join(dir, "ssh")
	check := func(flags string, want int, kind, stage string) {
		t.Helper()
		var out, stderr bytes.Buffer
		args := strings.Fields("run -t lab " + flags)
		if !strings.Contains(flags, "--script") {
			args = append(args, "--", "test")
		}
		code := run(args, &out, &stderr)
		data := out.Bytes()
		if stage == "prepare" {
			if len(data) != 0 {
				t.Fatal(out.String())
			}
			data = stderr.Bytes()
		} else if stderr.Len() != 0 {
			t.Fatal(stderr.String())
		}
		if bytes.HasPrefix(data, []byte("[")) {
			var rows []json.RawMessage
			if err := json.Unmarshal(data, &rows); err != nil || len(rows) != 1 {
				t.Fatal(out.String(), err)
			}
			data = rows[0]
		}
		var r runResult
		if err := json.Unmarshal(data, &r); err != nil || code != want || r.ErrorKind != kind || r.Stage != stage ||
			r.TimedOut != (kind == "timeout") || (r.TimedOut && r.Exit != 124) {
			t.Fatalf("%s: exit %d %s %s %v", flags, code, out.String(), stderr.String(), err)
		}
	}
	check("--json missing", 2, "host_not_found", "prepare")
	check("--ndjson --dry-run --hosts web,missing", 2, "host_not_found", "prepare")
	check("--json -t absent web", 2, "tenant_not_found", "prepare")
	check("--json --script - web", 2, "script_error", "prepare")
	check("--json locked", 2, "vault_locked", "prepare")
	masterEnv = "unused"
	check("--json locked", 2, "vault_error", "prepare")
	masterEnv = ""
	check("--json web", 2, "local_error", "run")
	if err := os.WriteFile(app.SSHProg, []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo 'user@web: Permission denied (publickey).' >&2
echo more >&2
exit "$TEST_STATUS"
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_STATUS", "255")
	check("--json -M 1 web", 255, "ssh_or_remote_exit", "ssh")
	check("--ndjson --tail 1 web", 255, "ssh_or_remote_exit", "ssh")
	check("--diff --json --hosts web", 1, "ssh_or_remote_exit", "ssh")
	t.Setenv("TEST_STATUS", "124")
	check("--json -T 1m web", 124, "remote_exit", "run")
	t.Setenv("TEST_STATUS", "0")
	check("--json web", 0, "", "")

	if err := os.WriteFile(app.SSHProg, []byte(`#!/bin/sh
if [ "$1" = -G ]; then exec sleep 15; fi
touch "$HOME/started"
`), 0755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	check("--json -T 100ms web", 124, "timeout", "run")
	if time.Since(start) > 10*time.Second {
		t.Fatal("waited for the probe to finish")
	}
	check("--ndjson -T 1ns --hosts web", 1, "timeout", "run")
	if _, err := os.Stat(filepath.Join(dir, "started")); !os.IsNotExist(err) {
		t.Fatal("command started after the probe timed out")
	}
}
