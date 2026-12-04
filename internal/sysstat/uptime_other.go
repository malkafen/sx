//go:build !linux && !darwin

package sysstat

import (
	"errors"
	"time"
)

// Uptime is not known on this system.
func Uptime() (time.Duration, error) { return 0, errors.New("uptime: unsupported system") }
