package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestRunValidationOrder(t *testing.T) {
	marker := emptyTenantSetup(t)
	for _, tc := range []struct{ args, message string }{
		{"--and=! --json --ndjson", `bad value "!" for -and`},
		{"--exclude=, --diff", `bad value "," for -exclude`},
		{"--dry-run=maybe -P 0", `bad value "maybe" for -dry-run`},
		{"--dry-run --dry-run=false --json --ndjson", "conflicting --dry-run values"},
		{"--hosts --dry-run --json --ndjson", "use option=--dry-run for a literal value"},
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
		{"db -T 3 -- uptime --json", "-T goes before the target"},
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
