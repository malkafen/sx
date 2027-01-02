package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCopyJSON(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
echo private
echo private >&2
case "$*" in
*fail*) exit 5 ;;
*slow*) sleep 10 ;;
esac
`)
	for _, tc := range []struct {
		args, status, kind, direction string
		exit                          int
	}{
		{"web1:private .", "ok", "", "download", 0},
		{"private web1:fail", "failed", "transfer_failed", "upload", 5},
		{"--dry-run web1:private .", "planned", "", "download", 0},
		{"--dry-run private web1:dst", "failed", "prepare_failed", "upload", 2},
		{"-T 100ms web1:slow .", "failed", "timeout", "download", 124},
		{"private:src .", "failed", "prepare_failed", "", 2},
		{"--unknown private", "failed", "usage", "", 64},
		{"-T private", "failed", "usage", "", 64},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var out, diag bytes.Buffer
			code := cpSub(strings.Fields("--json -t lab "+tc.args), &out, &diag)
			var got copyReport
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || diag.Len() != 0 || strings.Contains(out.String(), "private") {
				t.Fatalf("stdout %q, stderr %q: %v", out.String(), diag.String(), err)
			}
			if code != tc.exit || got.copyStatus != (copyStatus{tc.status, tc.exit, tc.kind}) || got.Hosts == nil {
				t.Fatalf("exit %d, report %+v", code, got)
			}
			checkCopyHost(t, got, tc.direction, tc.args)
		})
	}
	if code := cpSub([]string{"--json"}, failingOutput{}, new(bytes.Buffer)); code != 1 {
		t.Fatalf("failed report write: exit %d", code)
	}
}

func checkCopyHost(t *testing.T, got copyReport, direction, args string) {
	t.Helper()
	if direction == "" {
		if len(got.Hosts) != 0 {
			t.Errorf("unexpected hosts %+v", got.Hosts)
		}
		return
	}
	if len(got.Hosts) != 1 || got.Hosts[0].Host != "web1" || got.Hosts[0].Direction != direction {
		t.Fatalf("wrong destination %+v", got)
	}
	r := got.Hosts[0]
	if r.copyStatus != got.copyStatus || r.TimedOut != (got.Exit == 124) || got.DryRun != strings.Contains(args, "--dry-run") {
		t.Errorf("inconsistent report %+v", got)
	}
}
