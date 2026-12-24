package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestTextOutputWriteError(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, dir)
	}
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{
		{Name: "db1", Host: "192.0.2.1", Groups: []string{"all"}},
		{Name: "web1", Host: "192.0.2.2", Groups: []string{"all", "web"}},
	}}); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })

	for _, args := range []string{
		"-l -t lab",
		"-l --json -t lab",
		"run -t lab -g web -- x",
		"run -t lab -g web -M 4 -- x",
		"run -t lab -g web --json -- x",
	} {
		var stderr bytes.Buffer
		if code := run(strings.Fields(args), failingOutput{}, &stderr); code != 1 || strings.Count(stderr.String(), "sx: write failed\n") != 1 {
			t.Errorf("%s: exit %d, stderr %q", args, code, stderr.String())
		}
	}

	var out, stderr bytes.Buffer
	code := run(strings.Fields("run -t lab -g all -- x"), failingOutput{}, &stderr)
	for _, want := range []string{"db1  | warn lab.db1\n", "web1 | warn lab.web1\n", "sx: write failed\n", "sx: 1 of 2 hosts failed: db1 (exit 3)\n"} {
		if code != 1 || !strings.Contains(stderr.String(), want) {
			t.Errorf("exit %d, stderr %q lacks %q", code, stderr.String(), want)
		}
	}

	for _, group := range []string{"web", "all"} {
		out.Reset()
		if code := run([]string{"run", "-t", "lab", "-g", group, "--", "x"}, &out, failingOutput{}); code != 1 || !strings.Contains(out.String(), "web1 | no newline\n") {
			t.Errorf("failed stderr, group %s: exit %d, stdout %q", group, code, out.String())
		}
	}
}

func TestLineWriterKeepsError(t *testing.T) {
	w := &lineWriter{mu: &sync.Mutex{}, w: failingOutput{}}
	if n, err := w.Write([]byte("a\nb\n")); n != 4 || err != nil {
		t.Fatalf("wrote %d, %v", n, err)
	}
	if w.err == nil {
		t.Fatal("missing write error")
	}
}
