package sysstat

import (
	"time"

	"golang.org/x/sys/unix"
)

// Uptime is how long this machine has been running.
func Uptime() (time.Duration, error) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return 0, err
	}
	return time.Since(time.Unix(tv.Unix())), nil
}
