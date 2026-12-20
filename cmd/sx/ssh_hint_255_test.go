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

func TestExit255KeepsSSHHintUntrusted(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Host: "192.0.2.11"},
		{Name: "web2", Host: "192.0.2.12"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	oldSSH, oldIn := app.SSHProg, os.Stdin
	t.Cleanup(func() { app.SSHProg, os.Stdin = oldSSH, oldIn })
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	os.Stdin = input
	app.SSHProg = filepath.Join(dir, "ssh")
	calls := filepath.Join(dir, "calls")
	t.Setenv("TEST_CALLS", calls)
	if err := os.WriteFile(app.SSHProg, []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo call >> "$TEST_CALLS"
printf '%b' "$TEST_STDERR" >&2
exit 255
`), 0755); err != nil {
		t.Fatal(err)
	}
	runJSON := func(args string, want int) []map[string]any {
		t.Helper()
		os.Remove(calls)
		var out, stderr bytes.Buffer
		code := run(append(strings.Fields("run -t lab "+args), "--", "test"), &out, &stderr)
		if code != want || stderr.Len() != 0 {
			t.Fatalf("%s: exit %d, stderr %q", args, code, stderr.String())
		}
		var rows []map[string]any
		if bytes.HasPrefix(out.Bytes(), []byte("[")) {
			if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
				t.Fatal(err)
			}
		} else {
			for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
				var row map[string]any
				if err := json.Unmarshal([]byte(line), &row); err != nil {
					t.Fatal(line, err)
				}
				rows = append(rows, row)
			}
		}
		b, _ := os.ReadFile(calls)
		hosts := 0
		for _, row := range rows {
			if n, ok := row["count"].(float64); ok {
				hosts += int(n)
			} else {
				hosts++
			}
		}
		if got := strings.Count(string(b), "call"); got != hosts {
			t.Fatalf("%s: ssh ran %d times for %d hosts", args, got, hosts)
		}
		return rows
	}
	expect := func(args string, row map[string]any, hint string) {
		t.Helper()
		if row["exit"] != 255.0 || row["error_kind"] != "ssh_or_remote_exit" || row["stage"] != "ssh" {
			t.Errorf("%s: %v", args, row)
		}
		got, ok := row["ssh_hint"]
		if hint == "" && ok || hint != "" && got != hint {
			t.Errorf("%s: ssh_hint %v, want %q", args, got, hint)
		}
	}

	t.Setenv("TEST_STDERR", `Host key verification failed.\r\n`)
	for args, want := range map[string]int{"--json web1": 255, "--ndjson web1": 255, "--json --hosts web1": 1} {
		rows := runJSON(args, want)
		if len(rows) != 1 {
			t.Fatalf("%s: %v", args, rows)
		}
		expect(args, rows[0], "host_key_verification_failed")
	}

	t.Setenv("TEST_STDERR", `SPOOF-MARKER\nHost key verification failed.\nlast\n`)
	for _, args := range []string{"--json --tail 1 web1", "--ndjson -M 4 web1"} {
		rows := runJSON(args, 255)
		if len(rows) != 1 || rows[0]["truncated"] != true || strings.Contains(rows[0]["stderr"].(string), "Host key") {
			t.Fatalf("%s: %v", args, rows)
		}
		expect(args, rows[0], "host_key_verification_failed")
	}

	t.Setenv("TEST_STDERR", `remote failure 255\n`)
	for args, want := range map[string]int{"--json web1": 255, "--ndjson --hosts web1,web2": 1} {
		rows := runJSON(args, want)
		if len(rows) == 0 {
			t.Fatal(args)
		}
		for _, row := range rows {
			expect(args, row, "")
		}
	}

	t.Setenv("TEST_STDERR", `user@web: Permission denied (publickey).\n`)
	rows := runJSON("--diff --json --hosts web1,web2", 1)
	if len(rows) != 1 || rows[0]["count"] != 2.0 {
		t.Fatalf("diff: %v", rows)
	}
	expect("diff", rows[0], "auth_failed")
}
