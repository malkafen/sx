package main

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/creack/pty"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func checkRunSub(t *testing.T, args string, want int, diagnostic string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	code := runSub(strings.Fields(args), &out, &stderr)
	if code != want || stderr.String() != diagnostic {
		t.Fatalf("%s: exit %d, stdout %q, stderr %q, want exit %d and %q", args, code, out.String(), stderr.String(), want, diagnostic)
	}
	return out.String()
}

func TestRunLongFlags(t *testing.T) {
	var o runOptions
	var names []string
	o.flags().VisitAll(func(f *flag.Flag) {
		if len(f.Name) > 1 {
			names = append(names, f.Name)
		}
	})
	want := slices.Clone(runLongFlags)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("registered %q, runLongFlags %q", names, want)
	}
}

func TestRunBeforeTenant(t *testing.T) {
	snapshotSetup(t, "#!/bin/sh\necho called >> \"$HOME/calls\"\n")
	for _, tc := range []struct{ args, message string }{
		{"--dry-run --dry-run=false -T 0", `bad value "0" for -T`},
		{"--json -T -1s", `bad value "-1s" for -T`},
		{"--ndjson -M 1048577M", `bad value "1048577M" for -M`},
		{"--summary --tail -1", `bad value "-1" for -tail`},
		{"--script file web1 -- x", `bad value "file" for -script`},
		{"--script - --script -", `bad value "-" for -script`},
		{"--hosts web1,,web2 -g web", `bad value "web1,,web2" for -hosts`},
		{"--regex [ -g web", `bad value "[" for -regex`},
		{"--regex web --regex db", `bad value "db" for -regex`},
		{"--and=,", `bad value "," for -and`},
		{"--dry-run --dry-run=false --exclude --", "conflicting --dry-run values"},
		{"--exclude -- --hosts --dry-run", "use --exclude=-- for a literal group"},
		{"-P 0 -g bad!", "-P needs a number from 1"},
		{"-g bad! -g ,", `invalid group "bad!": use [A-Za-z0-9_.-], up to 32 chars`},
		{"-g , -g bad!", "-g needs a group name"},
		{"-g web --hosts web1 --regex web", "choose --hosts, -g or --regex"},
		{"--script - --diff", "--script - needs one target or selection and no command"},
		{"--and web --diff", "--and and --exclude need -g, --hosts or --regex"},
		{"--diff --dry-run -g web web1 -- x", "--diff conflicts with --dry-run and --ndjson"},
		{"-g web web1 -- x --json", "-g goes without a target"},
		{"-g web -- -- echo --dry-run=1 --json", "--dry-run=1 goes before --"},
		{"-t missing --json web1 --", "a command is needed after --"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if out := checkRunSub(t, tc.args, 64, "sx run: "+tc.message+"\n"+synopsis(runUsage)); out != "" {
				t.Errorf("stdout %q", out)
			}
		})
	}
	if out := checkRunSub(t, "-t missing --script - -h", 0, ""); out != runUsage {
		t.Errorf("help %q", out)
	}
	if out := checkRunSub(t, "--dry-run --script - user@192.0.2.1", 0, ""); out != "global: 1 host(s)\nuser@192.0.2.1:22  vault=false\n" {
		t.Errorf("preview %q", out)
	}
	entries, err := os.ReadDir(paths.Home())
	if err != nil || len(entries) != 1 || entries[0].Name() != "ssh" {
		t.Fatalf("unexpected home contents %v, %v", entries, err)
	}
}

func TestRunValidatedOptions(t *testing.T) {
	for _, tc := range []struct {
		args, rest, groups, command string
		compact                     bool
		dryFlags                    int
		message                     string
	}{
		{"--dry-run -dry-run=true web1 -p 22 -- x", "web1 -p 22 -- x", "", "", false, 0, ""},
		{"--tail 2 -g web,db,web -- echo ok", "echo ok", "web db", "echo ok", true, 0, ""},
		{"--only-failed --script - web1", "web1 -- sh -s", "", "", true, 0, ""},
		{"--script - -g web --and prod", "sh -s", "web", "sh -s", false, 0, ""},
		{"--dry-run --json --ndjson --summary -g web -- x", "x", "", "", false, 0, "--json or --ndjson, not both"},
		{"--summary --tail 1 -M 1m -g web -- x", "x", "", "", false, 0, "--summary conflicts with output filters, --diff and --ndjson"},
		{"--dry-run --dry-run=false --summary web1", "web1", "", "", false, 2, "conflicting --dry-run values"},
		{"-g --dry-run --json --ndjson --tail 1 -- x", "x", "", "", false, -1, "use option=--dry-run for a literal value"},
		{"--tail 1 -M 1k --dry-run -g web -- x", "x", "", "", false, 0, "choose --tail or -M"},
		{"--summary --dry-run -P 0 -g web", "", "", "", true, 0, "--dry-run has no results to filter"},
		{"--only-failed -g web -g db --regex x -- x", "x", "db", "", true, 0, "repeated -g: use one comma-separated list"},
		{"--script - -g web --regex x -- x", "x", "web", "", false, 0, "choose -g or --regex"},
		{"--script - --hosts web1 extra", "extra", "", "", false, 0, "--script - needs one target or selection and no command"},
		{"--hosts web1 --diff --dry-run x", "x", "", "", false, 0, "selection needs -- before the command"},
		{"--script - --diff web1", "web1 -- sh -s", "", "", false, 0, "--diff needs -g, --hosts or --regex"},
		{"-g web --diff --ndjson web1 -- x", "web1 -- x", "web", "", false, 0, "--diff conflicts with --dry-run and --ndjson"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var o runOptions
			args := strings.Fields(tc.args)
			fs := o.flags()
			if err := fs.Parse(args); err != nil {
				t.Fatal(err)
			}
			o.rest = fs.Args()
			msg := o.validate(args, fs)
			if msg != tc.message || o.compact != tc.compact || o.dryRunFlags != tc.dryFlags ||
				!slices.Equal(o.rest, strings.Fields(tc.rest)) || !slices.Equal(o.command, strings.Fields(tc.command)) ||
				!slices.Equal(o.sel.Groups, strings.Fields(tc.groups)) {
				t.Errorf("message %q, rest %q, groups %q, command %q, compact %t, dryRunFlags %d", msg, o.rest, o.sel.Groups, o.command, o.compact, o.dryRunFlags)
			}
		})
	}
}

func runScriptInput(t *testing.T) *os.File {
	t.Helper()
	in, err := os.CreateTemp(t.TempDir(), "script")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	t.Cleanup(func() { os.Stdin = old; in.Close() })
	if _, err := in.WriteAt([]byte("uptime\n"), 0); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestRunScriptOrder(t *testing.T) {
	snapshotSetup(t, fakeSSH)
	in := runScriptInput(t)
	for _, tc := range []struct{ flags, diagnostic string }{
		{"", "sx: tenant \"missing\" not found\n"},
		{"--ndjson", `{"exit":2,"error":"tenant \"missing\" not found","error_kind":"tenant_not_found","stage":"prepare"}` + "\n"},
	} {
		if out := checkRunSub(t, tc.flags+" -t missing --script - web1", 2, tc.diagnostic); out != "" {
			t.Errorf("stdout %q", out)
		}
		if pos, err := in.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
			t.Fatalf("script offset %d, %v", pos, err)
		}
	}
	dir, err := os.Open(paths.Home())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	os.Stdin = dir
	if out := checkRunSub(t, "--script - web1", 2, "sx: read script: read "+dir.Name()+": is a directory\n"); out != "" {
		t.Errorf("stdout %q", out)
	}
	if _, err := os.Stat(paths.TenantsDir()); !os.IsNotExist(err) {
		t.Fatalf("unexpected tenants directory: %v", err)
	}
	os.Stdin = in
	if err := os.WriteFile(paths.TenantsDir(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if out := checkRunSub(t, "--script - web1", 2, "sx: mkdir "+paths.TenantsDir()+": not a directory\n"); out != "" {
		t.Errorf("stdout %q", out)
	}
	if pos, err := in.Seek(0, io.SeekCurrent); err != nil || pos != 7 {
		t.Fatalf("script offset %d, %v", pos, err)
	}
}

func TestRunScriptCreatesGlobal(t *testing.T) {
	snapshotSetup(t, fakeSSH)
	runScriptInput(t)
	if out := checkRunSub(t, "--summary --script - user@192.0.2.1", 0, ""); out != "1 total, 1 succeeded, 0 failed\n" {
		t.Errorf("stdout %q", out)
	}
	for path, mode := range map[string]os.FileMode{
		paths.TenantDir(config.DefaultTenant): 0700,
		paths.HostsFile(config.DefaultTenant): 0600,
		paths.GeneratedSSHConfig():            0600,
	} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v, want %o", path, st, err, mode)
		}
	}
}

func TestRunSnapshotFailure(t *testing.T) {
	marker := emptyTenantSetup(t)
	root := filepath.Dir(paths.RuntimeDir())
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.RuntimeDir(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if out := checkRunSub(t, "-g web -- x", 2, "sx: mkdir "+paths.RuntimeDir()+": not a directory\n"); out != "" {
		t.Errorf("stdout %q", out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected ssh invocation: %v", err)
	}
}

func TestRunSerialOutput(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
while [ "$1" != -- ]; do shift; done
echo "start $2" >> "$HOME/events"
printf 'one\ntwoXmore'
printf 'err\nend\nmore' >&2
echo "end $2" >> "$HOME/events"
kill -TERM "$$"
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	var stdout, stderr string
	for _, host := range []string{"web1", "web2"} {
		prefix := host + " | "
		stdout += prefix + "one\n" + prefix + "twoX\n"
		stderr += prefix + "err\n" + prefix + "end\n" + prefix + "sx: stdout and stderr cut at 8 bytes\n" + prefix + "sx: interrupted\n"
	}
	stderr += "sx: 2 of 2 hosts failed: web1 (exit 143), web2 (exit 143)\n"
	if out := checkRunSub(t, "-t lab -P 1 -M 8 --hosts web2,web1 -- report", 1, stderr); out != stdout {
		t.Errorf("stdout %q, want %q", out, stdout)
	}
	want := "start lab.web1\nend lab.web1\nstart lab.web2\nend lab.web2\n"
	if data, err := os.ReadFile(filepath.Join(paths.Home(), "events")); err != nil || string(data) != want {
		t.Fatalf("events %q, %v", data, err)
	}
}

func TestRunParallelOrder(t *testing.T) {
	// web1 holds one slot until web4 starts. With two slots web2 and web3
	// must finish in order before either web1 or web4 can finish.
	for _, mode := range []string{"text", "--json", "--ndjson"} {
		t.Run(mode, func(t *testing.T) {
			snapshotSetup(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
while [ "$1" != -- ]; do shift; done
cd "$HOME" || exit 1
echo "start $2" >> events
echo first
echo warning >&2
case "$2" in
	lab.web1) echo ready > ready; read x < release ;;
	lab.web2) read x < ready ;;
	lab.web4) echo release > release ;;
esac
printf last
printf detail >&2
echo "end $2" >> events
`)
			for _, name := range []string{"ready", "release"} {
				if err := syscall.Mkfifo(filepath.Join(paths.Home(), name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			hosts := []string{"web1", "web2", "web3", "web4"}
			var f config.HostsFile
			for _, name := range hosts {
				f.Hosts = append(f.Hosts, config.Host{Name: name, Host: "192.0.2.1", Groups: []string{"web"}})
			}
			if err := config.SaveHosts("lab", &f); err != nil {
				t.Fatal(err)
			}
			checkParallelResults(t, mode, hosts)
			data, err := os.ReadFile(filepath.Join(paths.Home(), "events"))
			if err != nil {
				t.Fatal(err)
			}
			events := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(events) != 8 {
				t.Fatal(events)
			}
			slices.Sort(events[:2])
			slices.Sort(events[6:])
			want := "start lab.web1,start lab.web2,end lab.web2,start lab.web3,end lab.web3,start lab.web4,end lab.web1,end lab.web4"
			if strings.Join(events, ",") != want {
				t.Errorf("unexpected overlap: %q", events)
			}
		})
	}
}

func TestRunScriptTerminal(t *testing.T) {
	snapshotSetup(t, fakeSSH)
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := syscall.SetNonblock(int(tty.Fd()), true); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = tty
	defer func() { os.Stdin = old }()
	want := "sx run: --script - needs redirected stdin\n" + synopsis(runUsage)
	if out := checkRunSub(t, "--json --script - web1", 64, want); out != "" {
		t.Errorf("stdout %q", out)
	}
	if _, err := os.Stat(paths.ConfigRoot()); !os.IsNotExist(err) {
		t.Fatalf("unexpected config directory: %v", err)
	}
}

func checkParallelResults(t *testing.T, mode string, hosts []string) {
	t.Helper()
	const flags = "-t lab -T 20s -P 2 -g web "
	if mode == "text" {
		var out, stderr bytes.Buffer
		if code := runSub(strings.Fields(flags+"-- x"), &out, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		checkHostLines(t, hosts, out.String(), "first\nlast\n")
		checkHostLines(t, hosts, stderr.String(), "warning\ndetail\n")
		return
	}
	out := checkRunSub(t, flags+mode+" -- x", 0, "")
	var got []string
	for _, row := range runRows(t, mode, out) {
		got = append(got, row.Host)
		if row.Stdout != "first\nlast" || row.Stderr != "warning\ndetail" {
			t.Errorf("unexpected streams %s", out)
		}
	}
	if mode == "--ndjson" && len(got) == 4 {
		slices.Sort(got[2:])
		hosts = []string{"web2", "web3", "web1", "web4"}
	}
	if !slices.Equal(got, hosts) {
		t.Errorf("%s: %s", mode, out)
	}
}

func checkHostLines(t *testing.T, hosts []string, output, want string) {
	t.Helper()
	got := make(map[string]string)
	for line := range strings.Lines(output) {
		host, text, ok := strings.Cut(line, " | ")
		if !ok || !slices.Contains(hosts, host) {
			t.Fatalf("unexpected line %q", line)
		}
		got[host] += text
	}
	for _, host := range hosts {
		if got[host] != want {
			t.Errorf("%s: got %q, want %q", host, got[host], want)
		}
	}
}
