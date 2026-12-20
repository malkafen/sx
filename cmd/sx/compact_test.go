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

func TestTailWriter(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"", ""}, {"a\n", "a\n"}, {"a\nb", "a\nb"}, {"a\nb\nc", "b\nc"},
		{"a\r\n\n€\n", "\n€\n"}, {"\n\n\n", "\n\n"},
		{strings.Repeat("x", 100000) + "\ny\nz", "y\nz"},
	} {
		for _, size := range []int{1, 7, len(tc.input) + 1} {
			w := tailWriter{limit: 2}
			for i := 0; i < len(tc.input); i += size {
				w.Write([]byte(tc.input[i:min(i+size, len(tc.input))]))
			}
			if w.buf.String() != tc.want || w.cut != (tc.want != tc.input) {
				t.Fatalf("tail %q, cut %t", w.buf.String(), w.cut)
			}
		}
	}
}

func TestCompactOutput(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Presets: map[string]config.Preset{"via": {Jump: "web1"}}, Hosts: []config.Host{
		{Name: "db1", Host: "192.0.2.1", Groups: []string{"all"}},
		{Name: "web1", Host: "192.0.2.2", Groups: []string{"all"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	check := func(flags string, want int) (string, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		if got := run(strings.Fields("run -t lab "+flags+" -- x"), &out, &stderr); got != want {
			t.Fatalf("%s: exit %d %s %s", flags, got, out.String(), stderr.String())
		}
		return out.String(), stderr.String()
	}
	out, errOut := check("--summary --json -g all", 1)
	if out != "{\"total\":2,\"success\":1,\"failed\":1,\"failed_hosts\":[\"db1\"]}\n" || errOut != "" {
		t.Fatal(out, errOut)
	}
	out, errOut = check("--summary db1", 3)
	if out != "1 total, 0 succeeded, 1 failed: db1\n" || errOut != "" {
		t.Fatal(out, errOut)
	}
	for _, flags := range []string{"--json", "--ndjson", "--diff --json"} {
		out, errOut = check("--only-failed --tail 1 -g all "+flags, 1)
		if !json.Valid([]byte(out)) || strings.Contains(out, "web1") || !strings.Contains(out, "db1") ||
			!strings.Contains(out, "truncated") || !strings.Contains(out, "no newline") || strings.Contains(out, "on lab") || errOut != "" {
			t.Fatal(out, errOut)
		}
	}
	out, errOut = check("--only-failed --tail 1 -g all", 1)
	if out != "db1  | no newline\n" || strings.Contains(errOut, "web1") || !strings.Contains(errOut, "warn lab.db1") {
		t.Fatal(out, errOut)
	}
	out, _ = check("--only-failed --json web1", 0)
	if out != "[]\n" {
		t.Fatal(out)
	}
	out, _ = check("--tail 1 db1", 3)
	if out != "no newline" {
		t.Fatal(out)
	}
	out, _ = check("--preset via --only-failed --json --hosts web1", 1)
	var failed []runResult
	if err := json.Unmarshal([]byte(out), &failed); err != nil || len(failed) != 1 || failed[0].Error == "" || failed[0].ErrorKind != "prepare_failed" || failed[0].Exit != exitNotRun {
		t.Fatal(out, err)
	}
	const sameTail = "#!/bin/sh\nfor arg in \"$@\"; do [ \"$arg\" = -G ] && exit 0; done\necho \"$*\"\necho end\n"
	if err := os.WriteFile(prog, []byte(sameTail), 0755); err != nil {
		t.Fatal(err)
	}
	out, _ = check("--diff --tail 1 -g all", 0)
	if strings.Count(out, "stdout: end") != 2 || strings.Contains(out, "lab.") {
		t.Fatal(out)
	}
	for _, flags := range []string{"--summary --ndjson", "--summary --only-failed", "--tail 0", "--tail 1 -M 1", "--dry-run --tail 3"} {
		check(flags+" -g all", exitUsage)
	}
}
