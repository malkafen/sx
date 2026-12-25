package runner

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func waitForExit(pid int) error {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err != unix.EINTR {
			return err
		}
	}
}

// A foreground group can include unrelated pipeline members. Pin only
// descendants of this command before a signal can orphan the jump hosts.
func foregroundCleanup(pid int) func() {
	if self, err := os.Readlink("/proc/self"); err != nil || self != strconv.Itoa(os.Getpid()) {
		return nil
	}
	group := unix.Getpgrp()
	children := make(map[int]int)
	var collect func(int)
	collect = func(parent int) {
		path := fmt.Sprintf("/proc/%d/task/%d/children", parent, parent)
		data, _ := os.ReadFile(path)
		for _, name := range strings.Fields(string(data)) {
			child, err := strconv.Atoi(name)
			if _, seen := children[child]; err != nil || seen {
				continue
			}
			fd, err := unix.PidfdOpen(child, 0)
			if err != nil {
				continue
			}
			// Either PID could have been reused while opening the pidfd.
			current, _ := os.ReadFile(path)
			pg, _ := unix.Getpgid(child)
			if pg != group || !slices.Contains(strings.Fields(string(current)), name) ||
				parent != pid && unix.PidfdSendSignal(children[parent], 0, nil, 0) != nil {
				unix.Close(fd)
				continue
			}
			children[child] = fd
			collect(child)
		}
	}
	collect(pid)
	return func() {
		for child, fd := range children {
			// A ControlPersist master may have started its own session.
			if pg, err := unix.Getpgid(child); err == nil && pg == group {
				_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
			}
			unix.Close(fd)
		}
	}
}
