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

func TestGroupVaultPreparationFailure(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if err := app.AddHost("lab", config.Host{Name: "db1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	const master = "test master phrase"
	if err := app.SetPassword("lab", master, "db1", "synthetic password"); err != nil {
		t.Fatal(err)
	}
	oldMaster := masterEnv
	masterEnv = master
	t.Cleanup(func() { masterEnv = oldMaster })
	marker := filepath.Join(dir, "ran")
	t.Setenv("TEST_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 1; done
echo ran > "$TEST_MARKER"
`), 0755); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := run([]string{"run", "-t", "lab", "--hosts", "db1,web1", "--json", "--", "true"}, &out, &stderr)
	if left := snapshotFiles(t); len(left) != 0 {
		t.Errorf("snapshot left: %v", left)
	}
	var failure struct {
		Error string `json:"error"`
		Kind  string `json:"error_kind"`
	}
	if code != exitNotRun || out.Len() != 0 || json.Unmarshal(stderr.Bytes(), &failure) != nil ||
		!strings.HasPrefix(failure.Error, "db1: ssh -G ") || failure.Kind != "prepare_failed" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), stderr.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ssh ran after vault preparation failed")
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
	out, errOut = check("--preset via --only-failed --json --hosts db1,web1", 2)
	var failed struct {
		Exit  int    `json:"exit"`
		Error string `json:"error"`
		Kind  string `json:"error_kind"`
		Stage string `json:"stage"`
	}
	if out != "" || json.Unmarshal([]byte(errOut), &failed) != nil || failed.Exit != exitNotRun || !strings.HasPrefix(failed.Error, "web1: ") || failed.Kind != "prepare_failed" || failed.Stage != "prepare" {
		t.Fatal(errOut)
	}
	_, errOut = check("--preset via --hosts db1,web1", 2)
	if !strings.Contains(errOut, "sx: web1: ") {
		t.Fatal(errOut)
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
