package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestBlankCommandRejected(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	calls := filepath.Join(dir, "calls")
	prog := filepath.Join(dir, "ssh")
	script := strings.Replace(fakeSSH, "\n", "\necho \"$*\" >> '"+calls+"'\n", 1)
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := app.SSHProg
	app.SSHProg = prog
	t.Cleanup(func() { app.SSHProg = old })
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []config.Host{
		{Name: "web1", Host: "192.0.2.1", Groups: []string{"web"}},
		{Name: "web2", Host: "192.0.2.2", Groups: []string{"web"}},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	const empty, needed = "the command is empty", "a command is needed after --"
	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"run", "-t", "lab", "web1", "--", ""}, empty},
		{[]string{"run", "-t", "lab", "--json", "web1", "--", ""}, empty},
		{[]string{"run", "-t", "lab", "--ndjson", "web1", "--", " "}, empty},
		{[]string{"run", "-t", "lab", "web1", "--", "", ""}, empty},
		{[]string{"run", "-t", "lab", "web1", "--", " \t", "\n"}, empty},
		{[]string{"run", "-t", "lab", "web1", ""}, empty},
		{[]string{"run", "-t", "lab", "web1", "-p", "22", "--", ""}, empty},
		{[]string{"run", "-t", "lab", "web1", "-l", "deploy", " "}, empty},
		{[]string{"run", "-t", "lab", "web1", "--"}, needed},
		{[]string{"run", "-t", "lab", "web1", "-p", "22", "--"}, needed},
		{[]string{"run", "-t", "lab", "-g", "web", "--", ""}, empty},
		{[]string{"run", "-t", "lab", "-g", "web", "--json", "--", "  "}, empty},
		{[]string{"run", "-t", "lab", "--hosts", "web1,web2", "--", "", " "}, empty},
		{[]string{"run", "-t", "lab", "--regex", "web.", "--", "\t"}, empty},
		{[]string{"run", "-t", "lab", "-g", "web", "--"}, needed},
		{[]string{"run", "-t", "lab", "-g", "web", "--", "--", " "}, empty},
		{[]string{"run", "-t", "lab", "--dry-run", "web1", "--", ""}, empty},
		{[]string{"run", "-t", "lab", "--dry-run", "--json", "-g", "web", "--", " "}, empty},
		{[]string{"-t", "lab", "web1", "--", ""}, empty},
		{[]string{"-t", "lab", "web1", "--", " ", ""}, empty},
		{[]string{"-t", "lab", "web1", ""}, empty},
		{[]string{"-t", "lab", "web1", "-p", "22", "--", "\n"}, empty},
		{[]string{"-t", "lab", "web1", "--"}, needed},
		{[]string{"-t", "lab", "web1", "-p", "22", "--"}, needed},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %q: exit %d, stdout %q, stderr %q; want %d, %q", c.args, code, out.String(), errOut.String(), exitUsage, c.err)
		}
	}
	if b, err := os.ReadFile(calls); !os.IsNotExist(err) {
		t.Fatalf("ssh ran for a blank command: %q %v", b, err)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "-t", "lab", "web1", "--", "printf", "%s", ""}, "on lab.web1: printf %s \n"},
		{[]string{"run", "-t", "lab", "-g", "web", "--", "echo", ""}, "web2 | on lab.web2: echo \n"},
		{[]string{"run", "-t", "lab", "web1", "--", "--", "echo", "ok"}, "on lab.web1: -- echo ok\n"},
		{[]string{"run", "-t", "lab", "-g", "web", "--", "--", "echo", "ok"}, "web1 | on lab.web1: -- echo ok\n"},
		{[]string{"run", "-t", "lab", "--hosts", "web1", "--", "--", "echo", "ok"}, "web1 | on lab.web1: -- echo ok\n"},
		{[]string{"-t", "lab", "web1", "--", "", "true"}, "on lab.web1:  true\n"},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != 0 || !strings.Contains(out.String(), c.want) {
			t.Errorf("sx %q: exit %d, stdout %q, stderr %q; want %q", c.args, code, out.String(), errOut.String(), c.want)
		}
	}

	for _, args := range [][]string{
		{"-t", "lab", "web1"},
		{"-t", "lab", "web1", "-p", "22"},
		{"-t", "lab", "web1", "-l", "--"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "needs a terminal") {
			t.Errorf("sx %q: exit %d, stderr %q; want an interactive session", args, code, errOut.String())
		}
	}
}
