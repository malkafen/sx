package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

// errKindNotRun marks hosts not started because sx was interrupted.
const errKindNotRun = "not_run"

type runDiagnostics struct {
	io.Writer
	json bool
}

func (d runDiagnostics) fail(kind string, err error) int {
	code := failureCode(err)
	if !d.json {
		fmt.Fprintln(d.Writer, "sx:", err)
		return code
	}
	var missing *app.MissingHostError
	switch {
	case code == exitDenied:
		kind = "policy_denied"
	case errors.As(err, &missing):
		kind = "host_not_found"
	case kind == "tenant_error" && errors.Is(err, config.ErrNotFound):
		kind = "tenant_not_found"
	}
	json.NewEncoder(d.Writer).Encode(struct {
		Exit  int    `json:"exit"`
		Error string `json:"error"`
		Kind  string `json:"error_kind"`
		Stage string `json:"stage"`
	}{code, err.Error(), kind, "prepare"})
	return code
}

// OpenSSH and a remote command can both return 255 and share stderr, so a
// remote command can print any of these lines. These hints must never decide
// whether to retry a command.
func sshHint(stderr string) string {
	for line := range strings.SplitSeq(stderr, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "Host key verification failed.":
			return "host_key_verification_failed"
		case strings.Contains(line, ": Permission denied (") && strings.HasSuffix(line, ")."):
			return "auth_failed"
		case strings.HasPrefix(line, "ssh: Could not resolve hostname "):
			return "dns_failed"
		case strings.HasPrefix(line, "ssh: connect to host "):
			switch {
			case strings.HasSuffix(line, ": Connection timed out"), strings.HasSuffix(line, ": Operation timed out"):
				return "connection_timeout"
			case strings.HasSuffix(line, ": Connection refused"):
				return "connection_refused"
			}
		}
	}
	return ""
}
