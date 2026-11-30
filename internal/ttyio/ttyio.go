// Package ttyio checks for an interactive terminal.
package ttyio

import (
	"os"

	"golang.org/x/term"
)

// Interactive reports whether stdin and stdout are terminals.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}
