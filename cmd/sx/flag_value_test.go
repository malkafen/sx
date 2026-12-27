package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestInvalidFlagValueQuotedInFull(t *testing.T) {
	for _, tc := range []struct{ cmd, flag, value, want string }{
		{"run", "-M", "1 for 2: bytes", `"1 for 2: bytes" for -M`},
		{"run", "--json", "a for flag b", `"a for flag b" for -json`},
		{"run", "--dry-run", "a for flag b", `"a for flag b" for -dry-run`},
		{"run", "--regex", "[ for flag x", `"[ for flag x" for -regex`},
		{"run", "-T", `"a" for b`, `"\"a\" for b" for -T`},
		{"cp", "-T", "1 for 2: s", `"1 for 2: s" for -T`},
		{"cp", "-r", "a for flag b", `"a for flag b" for -r`},
	} {
		t.Run(tc.cmd+" "+tc.flag, func(t *testing.T) {
			sub := runSub
			if tc.cmd == "cp" {
				sub = cpSub
			}
			var stdout, stderr bytes.Buffer
			code := sub([]string{tc.flag + "=" + tc.value}, &stdout, &stderr)
			got, _, _ := strings.Cut(stderr.String(), "\n")
			want := "sx " + tc.cmd + ": bad value " + tc.want
			if code != exitUsage || stdout.Len() != 0 || got != want {
				t.Fatalf("exit %d, stdout %q, stderr %q, want %q", code, stdout.String(), got, want)
			}
		})
	}
}
