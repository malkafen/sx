package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestRunDiff(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	f := config.HostsFile{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		f.Hosts = append(f.Hosts, config.Host{Name: name, Host: "192.0.2.1", Groups: []string{"web"}})
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	const script = `#!/bin/sh
for arg in "$@";do [ "$arg" = -G ] && exit 0; done
while [ "$1" != -- ];do shift;done
case "$2" in
 lab.a) echo version2;;
 *) echo version1;;
esac
case "$2" in
 lab.c) echo warn >&2;;
 lab.d) exit 3;;
esac
exit 0
`
	if err := os.WriteFile(prog, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	check := func(args string, want int) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(strings.Fields("run -t lab --diff "+args+" -- uptime"), &out, &stderr); code != want || want != exitUsage && stderr.Len() != 0 {
			t.Fatalf("%s: exit %d %s %s", args, code, out.String(), stderr.String())
		}
		return out.String()
	}
	text := check("-g web", 1)
	if !strings.HasPrefix(text, "2 hosts [b, e] exit=0\n  stdout: version1\n") || !strings.Contains(text, "stderr: warn") || !strings.Contains(text, "[d] exit=3") {
		t.Fatal(text)
	}
	for _, limit := range []string{"", "-M 3"} {
		data := check("--json -g web "+limit, 1)
		var groups []struct {
			Count, Exit    int
			Hosts          []string
			Stdout, Stderr string
			Truncated      bool
		}
		if err := json.Unmarshal([]byte(data), &groups); err != nil || len(groups) != 4 || groups[0].Count != 2 || strings.Join(groups[0].Hosts, ",") != "b,e" || groups[1].Hosts[0] != "a" || groups[2].Stderr == "" || groups[3].Exit != 3 || groups[0].Truncated != (limit != "") || strings.Contains(data, "duration_ms") {
			t.Fatal(data, err)
		}
	}
	check("--hosts a,b,e", 0)
	check("--ndjson -g web", exitUsage)
	check("--dry-run -g web", exitUsage)
	check("a", exitUsage)
}

func TestDiffErrors(t *testing.T) {
	results := []runResult{{Host: "a", Exit: 124, TimedOut: true, Error: "timeout"}, {Host: "b", Exit: 124}, {Host: "c", Exit: 2, Error: "failed", ErrorKind: "prepare_failed", Stage: "prepare"},
		{Host: "d", Exit: 2, Error: "failed", ErrorKind: "local_error", Stage: "run"}}
	var out bytes.Buffer
	if err := writeDiff(&out, io.Discard, results, true); err != nil || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"timed_out": true`) || strings.Count(out.String(), `"count": 1`) != 4 {
		t.Fatal(out.String(), err)
	}
	if err := writeDiff(failingOutput{}, io.Discard, results, false); err == nil {
		t.Fatal("ignored write failure")
	}
}
