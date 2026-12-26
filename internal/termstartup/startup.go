// Package termstartup suppresses the terminal color query during initialization.
package termstartup

import (
	"os"

	"golang.org/x/term"
)

var original string
var present, masked bool

func init() {
	// Bubble Tea v1 calls termenv in init, before sx can restore the terminal
	// on a signal. Keep this package independent of the UI so Go initializes
	// it before termenv, whose imports include text/template.
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	original, present = os.LookupEnv("TERM")
	masked = os.Setenv("TERM", "dumb") == nil
}

// Restore puts TERM back after Bubble Tea's init has finished.
func Restore() {
	if !masked {
		return
	}
	if present {
		os.Setenv("TERM", original)
	} else {
		os.Unsetenv("TERM")
	}
}
