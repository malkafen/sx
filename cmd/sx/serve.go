package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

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
	c, err := server.Dial(sock)
	var open []byte
	switch {
	case err == nil:
		if explicit {
			open, _ = json.Marshal(o)
		}
	case errors.Is(err, server.ErrNoServer):
		if err = startServer(args); err == nil {
			c, err = server.DialWait(sock, 5*time.Second)
		}
	}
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
