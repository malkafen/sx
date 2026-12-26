package main

import (
	"bytes"
	"testing"
)

func TestCapturedCutNotice(t *testing.T) {
	for _, tc := range []struct{ prefix, data, want string }{
		{"", "", "sx: output truncated\n"},
		{"web1 | ", "", "web1 | sx: output truncated\n"},
		{"web1 | ", "warn", "web1 | warn\nweb1 | sx: output truncated\n"},
		{"", "warn", "warn\nsx: output truncated\n"},
		{"", "warn\n", "warn\nsx: output truncated\n"},
	} {
		var stdout, stderr bytes.Buffer
		r := runResult{prefix: tc.prefix, Truncated: true, outData: new(outputChunks), errData: new(outputChunks)}
		r.outData.Write([]byte("abcd"))
		r.errData.Write([]byte(tc.data))
		wantOut := "abcd"
		if tc.prefix != "" {
			wantOut = tc.prefix + "abcd\n"
		}
		if err := writeCaptured(&stdout, &stderr, &r, true); err != nil || stderr.String() != tc.want || stdout.String() != wantOut {
			t.Errorf("prefix %q, data %q: stdout %q, stderr %q, error %v", tc.prefix, tc.data, stdout.String(), stderr.String(), err)
		}
	}
}
