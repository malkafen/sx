//go:build linux

package secure

import "golang.org/x/sys/unix"

// NoDump forbids ptrace attach and core dumps by same-uid processes, protecting
// decrypted secrets in memory.
func NoDump() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
