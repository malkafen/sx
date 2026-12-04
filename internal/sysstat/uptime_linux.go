package sysstat

import (
	"bytes"
	"os"
	"strconv"
	"time"
)

// Uptime is how long this machine has been running.
func Uptime() (time.Duration, error) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	f, _, _ := bytes.Cut(bytes.TrimSpace(b), []byte(" "))
	sec, err := strconv.ParseFloat(string(f), 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(sec * float64(time.Second)), nil
}
