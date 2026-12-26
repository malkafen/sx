package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestRunInvalidFlagValue(t *testing.T) {
	for _, tc := range []struct{ flag, value, want string }{
		{"-M", "1 for 2: bytes", `"1 for 2: bytes" for -M`},
		{"--json", "a for flag b", `"a for flag b" for -json`},
		{"--dry-run", "a for flag b", `"a for flag b" for -dry-run`},
		{"--regex", "[ for flag x", `"[ for flag x" for -regex`},
		{"-T", `"a" for b`, `"\"a\" for b" for -T`},
	} {
		var stderr bytes.Buffer
		_, code := parseRun([]string{tc.flag + "=" + tc.value}, io.Discard, &stderr)
		if got, _, _ := strings.Cut(stderr.String(), "\n"); code != exitUsage || got != "sx run: bad value "+tc.want {
			t.Errorf("%s: exit %d, stderr %q", tc.flag, code, got)
		}
	}
}

func TestRunValidationOrder(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, tc := range []struct{ args, message string }{
		{"--and=! --json --ndjson", `bad value "!" for -and`},
		{"--exclude=, --diff", `bad value "," for -exclude`},
		{"--dry-run=maybe -P 0", `bad value "maybe" for -dry-run`},
		{"--dry-run --dry-run=false --json --ndjson", "conflicting --dry-run values"},
		{"--hosts --dry-run --json --ndjson", "use option=--dry-run for a literal value"},
		{"--hosts db --exclude -- -- uptime", "use --exclude=-- for a literal group"},
		{"--json --ndjson --summary --diff", "--json or --ndjson, not both"},
		{"--summary --tail 2 -M 1k", "--summary conflicts with output filters, --diff and --ndjson"},
		{"--tail 2 -M 1k --dry-run", "choose --tail or -M"},
		{"--only-failed --dry-run -P 0", "--dry-run has no results to filter"},
		{"-P 0 -g ,", "-P needs a number from 1"},
		{"-g web -g , --hosts db", "-g needs a group name"},
		{"-g web --groups db --hosts db", "repeated -g: use one comma-separated list"},
		{"-g web --hosts db --regex db", "choose --hosts, -g or --regex"},
		{"-g web --regex db --script - --", "choose -g or --regex"},
		{"--and web --script - --", "--and and --exclude need -g, --hosts or --regex"},
		{"--script - --hosts db extra --", "--script - needs one target or selection and no command"},
		{"--hosts db --diff --ndjson", "selection needs -- before the command"},
		{"--diff --dry-run", "--diff needs -g, --hosts or --regex"},
		{"-g web --diff --ndjson", "--diff conflicts with --dry-run and --ndjson"},
		{"-g web db -- uptime", "-g goes without a target"},
		{"-g web -- --", "a command is needed after --"},
		{"db -- uptime --json --dry-run", "--json goes before --"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := runSub(strings.Fields(tc.args), &out, &stderr)
			want := "sx run: " + tc.message + "\n" + synopsis(runUsage)
			if code != 64 || out.Len() != 0 || stderr.String() != want {
				t.Fatalf("exit %d, stdout %q, stderr %q, want exit 64 and %q", code, out.String(), stderr.String(), want)
			}
		})
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected ssh invocation: %v", err)
	}
}

func TestRunHelpBeforeConflicts(t *testing.T) {
	emptyTenantSetup(t)
	var out, stderr bytes.Buffer
	code := runSub([]string{"--json", "--ndjson", "--help"}, &out, &stderr)
	if code != 0 || out.String() != runUsage || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
}

type closedRunOutput struct{}

func (closedRunOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestRunJSONWriteFailure(t *testing.T) {
	emptyTenantSetup(t)
	var stderr bytes.Buffer
	code := runSub([]string{"--json", "web1", "--", "uptime"}, closedRunOutput{}, &stderr)
	if code != 1 || stderr.String() != "sx: io: read/write on closed pipe\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}

func TestMisplacedTargetOptions(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, tc := range []struct{ args, flag string }{
		{"-T5 -- hostname", "-T"},
		{"-T=5 -- hostname", "-T"},
		{"-T4 -- hostname", "-T"},
		{"-T! -- hostname", "-T"},
		{"-T 5 -- hostname", "-T"},
		{"-M64k -- hostname", "-M"},
		{"-M=64k -- hostname", "-M"},
		{"-M 64k -- hostname", "-M"},
		{"-i -- -T 30 -- false", "-T"},
		{"-vi -- -M=1k -- false", "-M"},
		{"--json -- hostname", "--json"},
		{"--timeout 5 -- hostname", "--timeout"},
		{"--unknown -- hostname", "--unknown"},
		{"--unknown", "--unknown"},
		{"-T 3 -- uptime --json", "-T"},
	} {
		for _, prefix := range []string{"", "run ", "run --dry-run ", "run --json "} {
			args := strings.Fields(prefix + "web1 " + tc.args)
			var out, stderr bytes.Buffer
			code := run(args, &out, &stderr)
			want := "sx run: " + tc.flag + " goes before the target\n"
			if prefix == "" {
				want = "sx: " + tc.flag + " goes before the target in sx run\n"
			}
			if code != exitUsage || out.Len() != 0 || stderr.String() != want {
				t.Errorf("sx %q: exit %d, stdout %q, stderr %q, want exit 64 and %q", args, code, out.String(), stderr.String(), want)
			}
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unexpected ssh invocation: %v", err)
	}
}

func TestSSHTargetOptions(t *testing.T) {
	emptyTenantSetup(t)
	for _, tc := range []struct{ args, want string }{
		{"-T -M -Tv -vT -MN -4 -vvv", "-T -M -Tv -vT -MN -4 -vvv"},
		{"-Tp 22", "-T -p 22"},
		{"-Ti-T5", "-T -i -T5"},
		{"-i -T5 -l --", "-i -T5 -l --"},
		{"-vi --json", "-v -i --json"},
		{"-i -T", "-i -T"},
	} {
		for _, prefix := range []string{"", "run "} {
			args := strings.Fields(prefix + "web1 " + tc.args + " -- echo -T5 --unknown")
			var out, stderr bytes.Buffer
			code := run(args, &out, &stderr)
			if code != 0 || !strings.Contains(out.String(), tc.want) || !strings.HasSuffix(out.String(), "echo -T5 --unknown\n") {
				t.Errorf("sx %q: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
			}
		}
	}
}

func TestRunRemoteExclude(t *testing.T) {
	for _, args := range []string{"web1 -- echo --exclude -- foo", "--hosts web1 -- echo --exclude -- foo", "web1 -i --exclude -- echo foo"} {
		var stderr bytes.Buffer
		if o, code := parseRun(strings.Fields(args), io.Discard, &stderr); code != 0 || o == nil {
			t.Errorf("%s: exit %d, stderr %q", args, code, stderr.String())
		}
	}
}
