package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (p *pane) failureReason(msg string) string {
	msg = strings.Join(strings.Fields(ansi.Strip(msg)), " ")
	msg = strings.TrimPrefix(msg, p.label()+": ")
	msg = strings.TrimPrefix(msg, p.label()+" (not saved): ")
	msg = strings.TrimPrefix(msg, "ssh: ")
	lower := strings.ToLower(msg)
	switch {
	case lower == "", lower == "exit 255", lower == "disconnected":
		return "connection lost"
	case strings.HasSuffix(lower, "connection refused"):
		return "server refused the connection"
	case strings.Contains(lower, "timed out"), lower == "timeout", strings.HasPrefix(lower, "connection timeout"):
		return "connection timed out"
	case lower == "closed by remote host", strings.HasPrefix(lower, "connection closed by "):
		return "server closed the connection"
	case lower == "reset by peer", strings.Contains(lower, "connection reset by "):
		return "server reset the connection"
	case strings.HasSuffix(lower, "broken pipe"):
		return "connection lost while sending data"
	case strings.HasSuffix(lower, "no route to host"), strings.HasSuffix(lower, "network is unreachable"):
		return "server unreachable"
	case strings.HasPrefix(lower, "could not resolve hostname "):
		return "could not resolve host name"
	case strings.Contains(lower, "permission denied ("):
		return "SSH authentication failed"
	}
	return msg
}
