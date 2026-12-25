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

func TestCommandErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "10.0.1.15"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"-t", "lab", "--preset", "missing", "web1", "--", "uptime"}, exitNotRun, "unknown preset"},
		{[]string{"-t", "lab", "--preset", "vpn"}, exitUsage, "needs a target"},
		{[]string{"-t", "lab", "web", "--", "uptime"}, exitNotRun, `"web" is not a saved host`},
		{[]string{"-t", "nosuch", "web1", "--", "uptime"}, exitNotRun, "not found"},
		{[]string{"-t", "lab", "-n", "x", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-g", "prod", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-f", "web", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--name=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--groups=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"--filter=", "web1", "--", "uptime"}, exitNotRun, "not with a command"},
		{[]string{"-t", "lab", "-g", "bad!", "web1"}, exitUsage, `invalid group "bad!"`},
		{[]string{"-t", "lab", "-g", "prod"}, exitUsage, "-g needs a target"},
		{[]string{"-t", "lab", "web1"}, exitUsage, "needs a terminal"},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}

func TestEmptyCommandTarget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	old := app.SSHProg
	app.SSHProg = "true"
	t.Cleanup(func() { app.SSHProg = old })
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-t", "lab", "", "--", "uptime"},
		{"run", "-t", "lab", "", "--", "uptime"},
		{"run", "-t", "lab", "--json", "", "--", "uptime"},
	} {
		var out, stderr bytes.Buffer
		if code := run(args, &out, &stderr); code != exitNotRun || out.Len() != 0 || !strings.Contains(stderr.String(), "nothing to connect to") {
			t.Errorf("sx %q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
		}
	}
}

func TestTargetCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-p", "2222"}, false},
		{[]string{"--", "uptime"}, true},
		{[]string{"-J", "bastion", "uptime"}, true},
		{[]string{"-o", "--x", "--", "uptime"}, true},
		{[]string{"-l", "--"}, false},
		{[]string{"-i", "-T", "uptime"}, true},
		{[]string{"echo", "-T", "5"}, true},
	} {
		cmd, _, misplaced := targetCommand(c.args)
		if (len(cmd) > 0) != c.want || misplaced != "" {
			t.Errorf("targetCommand(%q): command %q, misplaced %q", c.args, cmd, misplaced)
		}
	}
}

func TestSSHFlagOrderHint(t *testing.T) {
	for _, c := range []struct {
		args []string
		hint bool
	}{
		{[]string{"-J", "bastion", "user@inner"}, true},
		{[]string{"-p", "22", "example.com"}, true},
		{[]string{"-c", "cipher", "example.com"}, true},
		{[]string{"-Z"}, false},
		{[]string{"-t"}, false},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != exitUsage || strings.Contains(errOut.String(), "ssh options go after the target") != c.hint {
			t.Errorf("sx %v: exit %d, stderr %q", c.args, code, errOut.String())
		}
	}
}

func TestUsageErrorShort(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"-J", "bastion", "web1"}, &out, &errOut)
	if want := "sx: unknown option -J: ssh options go after the target\n" + synopsis(usage); errOut.String() != want {
		t.Fatalf("stderr %q, want %q", errOut.String(), want)
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []config.Host{
		{Name: "web1", Host: "192.0.2.1", User: "deploy", Port: 2222, Groups: []string{"prod", "web"}},
		{Name: "db1", Host: "192.0.2.2", Jump: "web1", Note: "primary"},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"-t", "lab", "-l"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if s := out.String(); !strings.Contains(s, "NAME") || !strings.Contains(s, "web1  deploy@192.0.2.1:2222  -     prod,web\n") ||
		!strings.Contains(s, "db1   192.0.2.2              web1  -         primary\n") {
		t.Fatalf("table:\n%s", s)
	}
	out.Reset()
	if code := run([]string{"-l", "--json", "-t", "lab", "primary"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got []map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got) != 1 {
		t.Fatalf("json %v: %s", err, out.String())
	}
	if h := got[0]; h["name"] != "db1" || h["tenant"] != "lab" || h["alias"] != "lab.db1" || h["jump"] != "web1" || h["address"] != "192.0.2.2" {
		t.Fatalf("host %v", h)
	}
	out.Reset()
	if code := run([]string{"-l", "--json", "-t", "lab", "nomatch"}, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("no match: exit %d, %q", code, out.String())
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"-l", "-t", "nosuch"}, exitNotRun, `tenant "nosuch" not found`},
		{[]string{"--json", "-t", "lab"}, exitUsage, "--json goes with -l"},
		{[]string{"-l", "-g", "prod"}, exitUsage, "not for -l"},
	} {
		errOut.Reset()
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}

func TestBrokenTenantCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sx", "tenants", "lab", "hosts.yaml")
	if err := os.WriteFile(path, []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"-t", "lab", "web", "--", "true"}, {"run", "-t", "lab", "web", "--", "true"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "hosts.yaml") || !strings.Contains(errOut.String(), "yaml:") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errOut.String())
		}
	}
}

// fakeSSH prints the destination and the command; hosts named db* exit 3.
const fakeSSH = `#!/bin/sh
for a in "$@"; do [ "$a" = -G ] && exit 0; done
while [ $# -gt 0 ] && [ "$1" != -- ]; do shift; done
shift
dest=$1; shift
echo "on $dest: $*"
printf 'warn %s\r\n' "$dest" >&2
printf 'no newline'
case $dest in *db*) exit 3;; *slow*) exec sleep 30;; esac
`

func TestRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0o755); err != nil {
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
		{Name: "db1", Host: "192.0.2.2", Groups: []string{"db"}},
		{Name: "web2", Host: "192.0.2.3", Groups: []string{"web", "prod"}},
		{Name: "slow1", Host: "192.0.2.4", Groups: []string{"slow"}},
	} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	for _, flags := range [][]string{{"--json"}, {"--dry-run", "--json"}} {
		args := append([]string{"run", "-t", "lab", "--regex", "web|web[12]"}, flags...)
		if code := run(append(args, "--", "uptime"), &out, &errOut); code != 0 || !strings.Contains(out.String(), "web1") || !strings.Contains(out.String(), "web2") || strings.Contains(out.String(), "db1") {
			t.Fatalf("regex: %d %s %s", code, out.String(), errOut.String())
		}
		out.Reset()
	}
	code := run([]string{"run", "-t", "lab", "-g", "web", "--", "uptime"}, &out, &errOut)
	o := out.String()
	if code != 0 || !strings.Contains(o, "web1 | on lab.web1: uptime\n") || !strings.Contains(o, "web1 | no newline\n") ||
		!strings.Contains(o, "web2 | on lab.web2: uptime\n") || strings.Contains(o, "db1") ||
		!strings.Contains(errOut.String(), "web1 | warn lab.web1\n") {
		t.Fatalf("group: exit %d\n%s\n%s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-g", "db,web", "--", "x"}, &out, &errOut)
	if code != 1 || !strings.HasSuffix(errOut.String(), "sx: 1 of 3 hosts failed: db1 (exit 3)\n") {
		t.Fatalf("group failure: exit %d\n%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-g", "db,prod", "--json", "--", "df", "-h"}, &out, &errOut)
	var rs []runResult
	if err := json.Unmarshal(out.Bytes(), &rs); err != nil || code != 1 || len(rs) != 2 {
		t.Fatalf("json: exit %d, %v\n%s%s", code, err, out.String(), errOut.String())
	}
	if rs[0].Host != "db1" || rs[0].Exit != 3 || rs[0].Stdout != "on lab.db1: df -h\nno newline" ||
		rs[1].Host != "web2" || rs[1].Exit != 0 || rs[1].Stderr != "warn lab.web2\r\n" {
		t.Fatalf("json results %+v", rs)
	}
	out.Reset()
	code = run([]string{"run", "-t", "lab", "--json", "db1", "--", "true"}, &out, &errOut)
	if err := json.Unmarshal(out.Bytes(), &rs); err != nil || code != 3 || len(rs) != 1 || rs[0].Host != "db1" {
		t.Fatalf("one host json: exit %d %v %+v", code, err, rs)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-T", "1", "-g", "slow,web", "--json", "--", "x"}, &out, &errOut)
	if err := json.Unmarshal(out.Bytes(), &rs); err != nil || code != 1 || len(rs) != 3 {
		t.Fatalf("timeout json: exit %d, %v\n%s%s", code, err, out.String(), errOut.String())
	}
	if rs[0].Host != "slow1" || !rs[0].TimedOut || rs[0].ErrorKind != "timeout" || rs[0].Stage != "run" || rs[0].Exit != 124 || rs[0].Error != "timed out after 1s" ||
		rs[0].Stdout != "on lab.slow1: x\nno newline" || rs[1].TimedOut || rs[1].Exit != 0 {
		t.Fatalf("timeout results %+v", rs)
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "--timeout=500ms", "-g", "slow,web", "--", "x"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "slow1 | sx: timed out after 500ms\n") ||
		!strings.HasSuffix(errOut.String(), "sx: 1 of 3 hosts failed: slow1 (timed out)\n") {
		t.Fatalf("timeout group: exit %d\n%s", code, errOut.String())
	}
	if code := run([]string{"run", "-t", "lab", "web1", "-T", "--", "x"}, &out, &errOut); code != 0 {
		t.Fatalf("ssh -T after the target: exit %d", code)
	}
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-T", "1s", "slow1", "--", "x"}, &out, &errOut)
	if code != 124 || !strings.HasSuffix(errOut.String(), "sx: slow1: timed out after 1s\n") {
		t.Fatalf("timeout one host: exit %d\n%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-M", "10", "--json", "-g", "web,db", "--", "x"}, &out, &errOut)
	rs = nil
	if err := json.Unmarshal(out.Bytes(), &rs); err != nil || code != 1 || len(rs) != 3 {
		t.Fatalf("max-output json: exit %d, %v\n%s%s", code, err, out.String(), errOut.String())
	}
	if rs[0].Stdout != "on lab.db1" || rs[0].Exit != 3 || !rs[0].Truncated || rs[0].Stderr != "warn lab.d" || rs[0].TimedOut {
		t.Fatalf("max-output results %+v", rs)
	}
	out.Reset()
	code = run([]string{"run", "-t", "lab", "--max-output=1k", "-g", "web", "--", "x"}, &out, &errOut)
	if code != 0 || strings.Contains(errOut.String(), "cut") {
		t.Fatalf("max-output not reached: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	out.Reset()
	code = run([]string{"run", "-t", "lab", "-M", "12", "-g", "web", "--", "x"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "web1 | on lab.web1:\n") ||
		!strings.Contains(errOut.String(), "web1 | warn lab.web\n") ||
		!strings.Contains(errOut.String(), "web1 | sx: stdout and stderr cut at 12 bytes\n") {
		t.Fatalf("max-output group: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-M", "4", "web1", "--", "x"}, &out, &errOut)
	if code != 0 || out.String() != "on l" || errOut.String() != "warn\nsx: web1: stdout and stderr cut at 4 bytes\n" {
		t.Fatalf("max-output one host: exit %d %q %q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-T", "1", "--ndjson", "-g", "slow,db,web", "--", "x"}, &out, &errOut)
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if code != 1 || len(lines) != 4 || errOut.Len() != 0 {
		t.Fatalf("ndjson: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	var last runResult
	if err := json.Unmarshal([]byte(lines[3]), &last); err != nil || last.Host != "slow1" || !last.TimedOut {
		t.Fatalf("ndjson: the slow host is not last: %v %+v", err, last)
	}
	out.Reset()
	code = run([]string{"run", "-t", "lab", "--ndjson", "db1", "--", "x"}, &out, &errOut)
	if err := json.Unmarshal(out.Bytes(), &last); err != nil || code != 3 || last.Host != "db1" || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("ndjson one host: exit %d %v %q", code, err, out.String())
	}
	out.Reset()
	code = run([]string{"run", "-t", "lab", "-g", "web", "--", "lsblk --json"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "web1 | on lab.web1: lsblk --json\n") {
		t.Fatalf("quoted --json: exit %d\n%s", code, out.String())
	}
	out.Reset()
	errOut.Reset()
	code = run([]string{"run", "-t", "lab", "-g", "web", "--", "grep", "--", "-x", "f"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "web1 | on lab.web1: grep -- -x f\n") {
		t.Fatalf("-- in the remote command: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"run", "-t", "lab", "--regex", "web1)|db(", "--", "x"}, exitUsage, "bad value"},
		{[]string{"run", "-t", "lab", "--regex", "[", "--", "x"}, exitUsage, "bad value"},
		{[]string{"run", "--regex", "", "--", "x"}, exitUsage, "bad value"},
		{[]string{"run", "--regex", "web", "-g", "web", "--", "x"}, exitUsage, "choose"},
		{[]string{"run", "--regex", "web", "web1", "--", "x"}, exitUsage, "needs --"},
		{[]string{"run", "-t", "lab", "--regex", "web", "--", "x"}, exitNotRun, "no hosts match"},
		{[]string{"run", "-t", "lab", "web1"}, exitUsage, "a command is needed"},
		{[]string{"run", "-t", "lab", "-g", "web"}, exitUsage, "a command is needed"},
		{[]string{"run", "-t", "lab", "-g", "web", "web1", "--", "x"}, exitUsage, "-g goes without a target"},
		{[]string{"run", "-t", "lab", "-P", "x", "-g", "web", "--", "x"}, exitUsage, `sx run: bad value "x" for -P`},
		{[]string{"run", "-t", "lab", "--json=x", "web1", "--", "x"}, exitUsage, `bad value "x" for -json`},
		{[]string{"run", "-g"}, exitUsage, "sx run: -g needs a value"},
		{[]string{"run", "-x"}, exitUsage, "sx run: unknown option -x"},
		{[]string{"run", "-t", "lab", "-g", "nosuch", "--", "x"}, exitNotRun, "no hosts in the groups nosuch"},
		{[]string{"run", "-t", "lab", "-P", "0", "-g", "web", "--", "x"}, exitUsage, "-P needs"},
		{[]string{"run", "-t", "lab", "-T", "0", "-g", "web", "--", "x"}, exitUsage, `bad value "0" for -T`},
		{[]string{"run", "-t", "lab", "--json", "--ndjson", "-g", "web", "--", "x"}, exitUsage, "--json or --ndjson, not both"},
		{[]string{"run", "-t", "lab", "web1", "--", "ls", "--ndjson"}, exitUsage, "--ndjson goes before --"},
		{[]string{"run", "-t", "lab", "-M", "1g", "-g", "web", "--", "x"}, exitUsage, `bad value "1g" for -M`},
		{[]string{"run", "-t", "lab", "-M", "0", "-g", "web", "--", "x"}, exitUsage, `bad value "0" for -M`},
		{[]string{"run", "-t", "lab", "web1", "--max-output=1k", "--", "x"}, exitUsage, "--max-output=1k goes before the target"},
		{[]string{"run", "-t", "lab", "-T", "soon", "web1", "--", "x"}, exitUsage, `bad value "soon" for -T`},
		{[]string{"run", "-t", "lab", "web1", "--timeout", "5", "--", "x"}, exitUsage, "--timeout goes before the target"},
		{[]string{"run", "-t", "lab", "web1", "-T", "1s", "--", "x"}, exitUsage, "-T goes before the target"},
		{[]string{"run", "-t", "lab", "web1", "-T", "1s", "x"}, exitUsage, "-T goes before the target"},
		{[]string{"run", "-t", "lab", "web1", "-M", "1k", "--", "x"}, exitUsage, "-M goes before the target"},
		{[]string{"run", "-t", "nosuch", "-g", "web", "--", "x"}, exitNotRun, "not found"},
		{[]string{"run", "-t", "lab", "-g", "web", "--", "cat", "/etc/passwd", "--json"}, exitUsage, "--json goes before --"},
		{[]string{"run", "-t", "lab", "-g", "web", "cat", "--json=true"}, exitUsage, "--json=true goes before --"},
		{[]string{"run", "-t", "lab", "web1", "--", "ls", "--json"}, exitUsage, "--json goes before --"},
		{[]string{"run", "-t", "lab", "web1", "--json", "--", "ls"}, exitUsage, "--json goes before the target"},
		{[]string{"run", "-t", "lab", "web1", "-p", "22", "-tenant=lab", "ls"}, exitUsage, "-tenant=lab goes before the target"},
	} {
		errOut.Reset()
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}

func TestCp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	for prog, body := range map[string]string{
		"ssh": fakeSSH,
		"scp": "#!/bin/sh\necho \"scp $*\"\nexit 5\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, prog), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldSSH, oldSCP := app.SSHProg, app.SCPProg
	app.SSHProg, app.SCPProg = filepath.Join(dir, "ssh"), filepath.Join(dir, "scp")
	t.Cleanup(func() { app.SSHProg, app.SCPProg = oldSSH, oldSCP })
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"web1", "web2", "db1", "-edge"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "192.0.2.1"}); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	code := run([]string{"cp", "-t", "lab", "-r", "./a:b", "dir", "db1:/tmp/x"}, &out, &errOut)
	if code != 5 || !strings.HasSuffix(out.String(), " -r -- ./a:b dir lab.db1:/tmp/x\n") {
		t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := run([]string{"cp", "-t", "lab", "web1:/etc/hosts", "."}, &out, &errOut); code != 5 ||
		!strings.HasSuffix(out.String(), " -- lab.web1:/etc/hosts .\n") {
		t.Fatalf("download: exit %d, out %q", code, out.String())
	}
	for _, c := range []struct{ src, dst, want string }{
		{"web1:/tmp/a\nb", ".", " -- lab.web1:/tmp/a\nb .\n"},
		{"file", "web1:/tmp/a\n", " -- file lab.web1:/tmp/a\n\n"},
	} {
		out.Reset()
		errOut.Reset()
		code := run([]string{"cp", "-t", "lab", c.src, c.dst}, &out, &errOut)
		if code != 5 || !strings.HasSuffix(out.String(), c.want) {
			t.Errorf("exit %d, out %q, err %q", code, out.String(), errOut.String())
		}
	}
	out.Reset()
	if code := run([]string{"cp", "-t", "lab", "--", "-edge:/tmp/x", "."}, &out, &errOut); code != 5 ||
		!strings.HasSuffix(out.String(), " -- lab.-edge:/tmp/x .\n") {
		t.Fatalf("download: exit %d, out %q", code, out.String())
	}
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"cp", "-t", "lab", "a"}, exitUsage, "a source and a target"},
		{[]string{"cp", "-t", "lab", "a", "b"}, exitUsage, "no remote path"},
		{[]string{"cp", "-x", "a", "b"}, exitUsage, "sx cp: unknown option -x\nusage: sx cp"},
		{[]string{"cp", "-t", "lab", "a", "web:/x"}, exitNotRun, `"web" is not a saved host`},
		{[]string{"cp", "-t", "lab", "a", "u@192.0.2.9:/x"}, exitNotRun, "not a saved host"},
		{[]string{"cp", "-t", "lab", "web1:/a", "db1:/b"}, exitNotRun, "one remote host per copy"},
		{[]string{"cp", "-t", "lab", "web1:/a", "db1:/b\nc", "."}, exitNotRun, "one remote host per copy"},
	} {
		errOut.Reset()
		if code := run(c.args, &out, &errOut); code != c.code || !strings.Contains(errOut.String(), c.err) {
			t.Errorf("sx %v: exit %d, stderr %q; want %d, %q", c.args, code, errOut.String(), c.code, c.err)
		}
	}
}

func TestCapWriter(t *testing.T) {
	for _, c := range []struct {
		left   int64
		writes []string
		want   string
		cut    bool
	}{
		{4, []string{"ab", "cдe", "f"}, "abc", true},
		{3, []string{"ab\xd0", "\xafz"}, "ab", true},
		{10, []string{"a\xd0", "\xafb"}, "aЯb", false},
		{10, []string{"a\xd0"}, "a\xd0", false},
		{2, []string{"\xff\xfe\xfd"}, "\xff\xfe", true},
		{3, []string{"abc\x80def"}, "abc", true},
		{3, []string{"abc", "\x80def"}, "abc", true},
		{3, []string{"aЯ\x80"}, "aЯ", true},
		{3, []string{"ab\xe2\x82\xac"}, "ab", true},
		{3, []string{"ab\xe2", "\x82", "\xac"}, "ab", true},
		{3, []string{"ab\xe2\x82x"}, "ab\xe2", true},
		{3, []string{"ab\xe2", "\x82", "x"}, "ab\xe2", true},
		{3, []string{"ab\xe2", "\x82"}, "ab\xe2", true},
	} {
		var b bytes.Buffer
		w := &capWriter{w: &b, left: c.left}
		for _, p := range c.writes {
			if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
				t.Fatalf("write %q: %d %v", p, n, err)
			}
		}
		w.close()
		if b.String() != c.want || w.cut != c.cut {
			t.Errorf("%d %q: got %q, cut %v; want %q, %v", c.left, c.writes, b.String(), w.cut, c.want, c.cut)
		}
	}
}

func TestPresetCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho \"$*\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	ssh, scp := app.SSHProg, app.SCPProg
	app.SSHProg, app.SCPProg = prog, prog
	t.Cleanup(func() { app.SSHProg, app.SCPProg = ssh, scp })
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	f := config.HostsFile{
		Defaults: config.Preset{User: "user"},
		Presets:  map[string]config.Preset{"vpn": {Jump: "gateway", User: "deploy"}},
		Hosts:    []config.Host{{Name: "gateway", Host: "192.0.2.1"}, {Name: "web", Host: "10.0.0.2", Groups: []string{"prod"}}},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"-t lab --preset vpn web -- uptime",
		"run -t lab --preset vpn web -- uptime",
		"run -t lab --preset vpn --json -g prod -- uptime",
		"cp -t lab --preset vpn file web:/tmp/",
	} {
		var out, stderr bytes.Buffer
		if code := run(strings.Fields(line), &out, &stderr); code != 0 || !strings.Contains(out.String(), "User=deploy") || !strings.Contains(out.String(), "ProxyJump=lab.gateway") {
			t.Errorf("%s: exit %d, %s %s", line, code, out.String(), stderr.String())
		}
	}
}

func TestMissingExactName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{{Name: "web10", Host: "192.0.2.1"}}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, args := range []string{
		"-t lab web1 -- uptime", "run -t lab web1 -- uptime", "run -t lab --json web1 -- uptime",
		"run -t lab --dry-run web1 -- uptime", "cp -t lab file web1:/tmp/",
		"run -t lab WEB10 -- uptime", "run -t lab missing -- uptime",
	} {
		var out, stderr bytes.Buffer
		if code := run(strings.Fields(args), &out, &stderr); code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "not a saved host") {
			t.Errorf("%s: exit %d, %s %s", args, code, out.String(), stderr.String())
		}
	}
}
