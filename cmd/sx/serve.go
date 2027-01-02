package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/ttyio"
	"github.com/malkafen/sx/internal/tui"
)

// underServer: this process is the TUI child of an sx server.
var underServer bool

// attach shows the TUI through the sx server: it connects to a running one
// (passing the tenant, filter and target of this command line when given)
// or starts one with these arguments.
func attach(args []string, o tui.Options, explicit bool, stderr io.Writer) int {
	sock, err := server.SocketPath()
	if err != nil {
		fmt.Fprintln(stderr, "sx: server:", err)
		return 1
	}
	var open []byte
	if explicit {
		open, _ = json.Marshal(o)
	}
	c, open, err := connectServer(sock, open, func() error { return startServer(args) })
	if err != nil {
		fmt.Fprintln(stderr, "sx: server:", err)
		return 1
	}
	r, err := relayClient(c, open)
	stderr = ttyio.Foreground(stderr)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, "sx:", err)
		return 1
	case r.Detached != "":
		fmt.Fprintf(stderr, "sx: %s; sx attaches again\n", r.Detached)
		return 0
	}
	return r.Code
}

const startupTimeout = 5 * time.Second

func lockStartup(dir string, timeout time.Duration) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	end := time.Now().Add(timeout)
	for {
		err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			break
		}
		left := time.Until(end)
		if left <= 0 {
			err = errors.New("timed out waiting for startup")
			break
		}
		time.Sleep(min(left, 20*time.Millisecond))
	}
	lock.Close()
	return nil, err
}

func connectServer(sock string, open []byte, start func() error) (net.Conn, []byte, error) {
	lock, err := lockStartup(filepath.Dir(sock), startupTimeout)
	if err != nil {
		return nil, nil, err
	}
	c, err := server.Dial(sock)
	if !errors.Is(err, server.ErrNoServer) {
		lock.Close()
		return c, open, err
	}
	if err := start(); err != nil {
		lock.Close()
		return nil, nil, err
	}
	c, err = server.DialWait(sock, startupTimeout)
	if err != nil {
		lock.Close()
		return nil, nil, err
	}
	return &startupConn{c, sync.OnceFunc(func() { lock.Close() })}, nil, nil
}

// The server gets its first request from argv. Until its first reply confirms
// attachment, a second hello could apply a filter before the first client attaches.
type startupConn struct {
	net.Conn
	release func()
}

func (c *startupConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.release()
	return n, err
}

func (c *startupConn) Close() error {
	c.release()
	return c.Conn.Close()
}

// startServer runs this program as the sx server in its own session, away
// from the terminal.
func startServer(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), server.RoleEnv+"=server")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// serve is the server process: the TUI runs as its child on a pty.
func serve(args []string) int {
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), server.RoleEnv+"=tui", server.InsideEnv+"=1")
	sock, err := server.SocketPath()
	if err != nil {
		return 1
	}
	code, err := server.Serve(sock, cmd)
	if err != nil {
		return 1
	}
	return code
}
