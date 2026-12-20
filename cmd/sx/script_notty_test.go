package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestRunScriptNoTTY(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "forced", Host: "192.0.2.1", Groups: []string{"tty"}, Options: map[string]string{"RequestTTY": "force"}},
		{Name: "via", Host: "192.0.2.2", Groups: []string{"tty"}, Jump: "forced"},
	}}
	if err := config.SaveHosts("edge", &f); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "ssh.log")
	prog := filepath.Join(dir, "ssh")
	// Without -T the fake behaves like ssh with a forced pty: it echoes the
	// script and ends lines with CRLF.
	if err := os.WriteFile(prog, []byte(fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
pty=yes
while [ "$1" != -- ]; do [ "$1" = -T ] && pty=no; shift; done
echo "$2 $pty" >> %q
shift 2
if [ $pty = yes ]; then
	tee /dev/stderr | "$@" | sed 's/$/\r/'
	exit 0
fi
exec "$@"
`, log)), 0755); err != nil {
		t.Fatal(err)
	}
	oldSSH, oldIn := app.SSHProg, os.Stdin
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg, os.Stdin = oldSSH, oldIn })
	check := func(args string, want int, pty string) string {
		t.Helper()
		if err := os.Remove(log); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		file, err := os.CreateTemp(dir, "input")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString("echo SX-NOTTY-MARK\nexit 5\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		os.Stdin = file
		var out, stderr bytes.Buffer
		if code := run(strings.Fields("run -t edge "+args), &out, &stderr); code != want {
			t.Fatalf("%s: exit %d %q %q", args, code, out.String(), stderr.String())
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if !strings.HasSuffix(line, " "+pty) {
				t.Fatalf("%s: pty %q, want %s", args, line, pty)
			}
		}
		return out.String()
	}
	for _, target := range []string{"forced", "via"} {
		var r []runResult
		data := check("--json --script - "+target, 5, "no")
		if err := json.Unmarshal([]byte(data), &r); err != nil || len(r) != 1 || r[0].Stdout != "SX-NOTTY-MARK\n" || r[0].Stderr != "" {
			t.Fatal(target, data, err)
		}
	}
	var rs []runResult
	data := check("-g tty --json --script -", 1, "no")
	if err := json.Unmarshal([]byte(data), &rs); err != nil || len(rs) != 2 {
		t.Fatal(data, err)
	}
	for _, r := range rs {
		if r.Exit != 5 || r.Stdout != "SX-NOTTY-MARK\n" || r.Stderr != "" {
			t.Fatal(r)
		}
	}
	if got := check("--script - forced", 5, "no"); got != "SX-NOTTY-MARK\n" {
		t.Fatalf("%q", got)
	}
	check("forced -- true", 0, "yes")
	check("--json forced -- true", 0, "yes")
	check("-g tty -- true", 0, "yes")
}
