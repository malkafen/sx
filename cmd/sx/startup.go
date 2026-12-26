package main

import (
	"github.com/muesli/termenv"

	"github.com/malkafen/sx/internal/termstartup"
)

func init() {
	termstartup.Restore()
	out := termenv.DefaultOutput()
	out.Profile = out.EnvColorProfile()
}
