package app

import (
	"io"
	"testing"
)

func TestEarlySSHFailure(t *testing.T) {
	for line, want := range map[string]string{
		"ssh: connect to host example.com port 22: Connection refused":           "connection refused",
		"ssh: Could not resolve hostname example.com: Name or service not known": "could not resolve host name",
		"Connection timed out during banner exchange":                            "timeout",
		"Connection timed out while connecting to example.com":                   "timeout",
	} {
		output := &tail{w: io.Discard}
		_, _ = io.WriteString(output, line+"\r\n")
		if got := (Result{Reason: output.reason()}).LostWhy(); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}
