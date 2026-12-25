package runner

import "golang.org/x/sys/unix"

// Unlike waitid on Darwin, NOTE_EXIT cannot mistake a stopped job for an exit.
func waitForExit(pid int) error {
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)
	unix.CloseOnExec(kq)
	var change unix.Kevent_t
	var events [1]unix.Kevent_t
	unix.SetKevent(&change, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	change.Fflags = unix.NOTE_EXIT
	for {
		_, err := unix.Kevent(kq, []unix.Kevent_t{change}, events[:], nil)
		if err == nil && events[0].Flags&unix.EV_ERROR != 0 {
			err = unix.Errno(events[0].Data)
		}
		if err == unix.EINTR {
			continue
		}
		if err == unix.ESRCH {
			return nil
		}
		return err
	}
}

// Darwin has no pidfds to signal descendants safely after reparenting.
func foregroundCleanup(pid int) func() { return nil }
