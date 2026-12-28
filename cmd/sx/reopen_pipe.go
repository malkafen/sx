package main

import (
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"
)

// POLLOUT leaves a window for another writer to fill the pipe. Reopening
// through procfs gives us O_NONBLOCK without changing the caller's flags.
// Some inherited pipes cannot be reopened, for example after a change of user.
func reopenPipe(f *os.File, st os.FileInfo) *os.File {
	if runtime.GOOS != "linux" || st.Mode()&os.ModeNamedPipe == 0 {
		return nil
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return nil
	}
	var private *os.File
	_ = rc.Control(func(fd uintptr) {
		flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
		if err != nil || flags&unix.O_ACCMODE == unix.O_RDONLY {
			return
		}
		name := "/proc/self/fd/" + strconv.Itoa(int(fd))
		out, err := os.OpenFile(name, flags|unix.O_NONBLOCK, 0)
		if err != nil {
			return
		}
		info, err := out.Stat()
		if err != nil || !os.SameFile(info, st) {
			out.Close()
			return
		}
		private = out
	})
	return private
}
