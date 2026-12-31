// Package termstartup keeps palette detection independent of the tmux server.
package termstartup

import "os"

var tmux = os.Getenv("TMUX")

func init() {
	// Lip Gloss initializes a writer that runs tmux info without a timeout.
	// Keep this package independent of the UI so it initializes first.
	if tmux != "" {
		os.Unsetenv("TMUX")
	}
}

// Restore exposes the inherited tmux session after the UI imports initialize.
func Restore() {
	if tmux != "" {
		os.Setenv("TMUX", tmux)
	}
}
