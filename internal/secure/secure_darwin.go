//go:build darwin

package secure

import "golang.org/x/sys/unix"

// NoDump denies debugger attach (PT_DENY_ATTACH).
func NoDump() error {
	return unix.PtraceDenyAttach()
}
