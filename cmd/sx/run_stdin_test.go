package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/creack/pty"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestRunStdinCapture(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "a", Host: "192.0.2.1", Groups: []string{"web"}},
		{Name: "b", Host: "192.0.2.2", Groups: []string{"web"}},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
while [ "$1" != -- ]; do shift; done
shift 2
exec "$@"
`), 0755); err != nil {
		t.Fatal(err)
	}
	oldSSH, oldIn := app.SSHProg, os.Stdin
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg, os.Stdin = oldSSH, oldIn })
	const script = "echo MARKER\nexit 7\n"
	input := func() *os.File {
		t.Helper()
		file, err := os.CreateTemp(dir, "input")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		if _, err := file.WriteString(script); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		return file
	}
	inputWith := func(body string) *os.File {
		t.Helper()
		file, err := os.CreateTemp(dir, "input")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		if _, err := file.WriteString(body); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		return file
	}
	check := func(args string, want int) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(strings.Fields("run -t lab "+args), &out, &stderr); code != want {
			t.Fatalf("%s: exit %d, want %d: %s %s", args, code, want, out.String(), stderr.String())
		}
		return out.String()
	}
	checkIO := func(args string, want int) (string, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(strings.Fields("run -t lab "+args), &out, &stderr); code != want {
			t.Fatalf("%s: exit %d, want %d: %s %s", args, code, want, out.String(), stderr.String())
		}
		return out.String(), stderr.String()
	}

	for _, flags := range []string{"", "--json", "--ndjson", "--tail 5", "--only-failed", "--only-failed --json", "-T 10s --json", "-M 64k --ndjson"} {
		os.Stdin = input()
		if got := check(flags+" a -- sh -s", 7); !strings.Contains(got, "MARKER") {
			t.Errorf("%q: %q", flags, got)
		}
	}
	os.Stdin = input()
	var sum struct {
		Failed      int      `json:"failed"`
		FailedHosts []string `json:"failed_hosts"`
	}
	if err := json.Unmarshal([]byte(check("--summary --json a -- sh -s", 7)), &sum); err != nil || sum.Failed != 1 {
		t.Fatal(sum, err)
	}

	for _, flags := range []string{"-g web --json", "--hosts a --json", "--regex a --ndjson", "-g web --summary"} {
		os.Stdin = input()
		if got := check(flags+" -- sh -s", 0); strings.Contains(got, "MARKER") {
			t.Errorf("%q read stdin: %q", flags, got)
		}
	}

	file := input()
	os.Stdin = file
	check("--dry-run --json a -- sh -s", 0)
	if off, err := file.Seek(0, io.SeekCurrent); err != nil || off != 0 {
		t.Fatalf("dry run read stdin: offset %d %v", off, err)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if _, err := w.WriteString("echo MARKER\n"); err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	var rs []runResult
	if err := json.Unmarshal([]byte(check("-T 1 --json a -- sh -s", 124)), &rs); err != nil || len(rs) != 1 || !rs[0].TimedOut || rs[0].Stdout != "MARKER\n" {
		t.Fatal(rs, err)
	}

	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skip("no pty:", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	if _, err := ptmx.WriteString("echo LEAK\nexit 9\n"); err != nil {
		t.Fatal(err)
	}
	os.Stdin = tty
	for _, flags := range []string{"--json", "--tail 5"} {
		if got := check(flags+" a -- sh -s", 0); strings.Contains(got, "LEAK") {
			t.Errorf("%q read the terminal: %q", flags, got)
		}
	}

	file = inputWith("printf abc >&2\nexit 7\n")
	os.Stdin = file
	_, errText := checkIO("-M 2 --script - a", 7)
	if errText != "ab\nsx: stderr cut at 2 bytes\n" {
		t.Fatalf("script truncation stderr: %q", errText)
	}

	file = inputWith("printf abc >&2\nexit 7\n")
	os.Stdin = file
	_, errText = checkIO("-M 2 --only-failed --script - a", 7)
	if errText != "ab\nsx: output truncated\n" {
		t.Fatalf("compact truncation stderr: %q", errText)
	}
}
