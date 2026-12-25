package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/vault"
)

// exitNotRun is the exit code when sx fails before ssh runs, so it differs
// from the remote command's codes and ssh's 255 in most cases.
const exitNotRun = 2

// exitDenied is the exit code when the policy of the tenant forbids a run or
// a copy.
const exitDenied = 3

func failureCode(err error) int {
	var denied *app.PolicyError
	if errors.As(err, &denied) {
		return exitDenied
	}
	return exitNotRun
}

// MasterEnv holds the master password of the vault for commands run
// without a terminal (scripts, agents). main takes it out of the
// environment at once.
const MasterEnv = "SX_MASTER"

var masterEnv string

// targetCommand finds the remote command, its optional -- separator and
// any sx run flag misplaced among the SSH options.
func targetCommand(args []string) (command []string, separated bool, misplaced string) {
	opts, command := runner.SplitSSHArgs(args)
	separated = len(opts)+len(command) < len(args)
	for i := 0; i < len(opts); i++ {
		a := opts[i]
		name, _, _ := strings.Cut(a[1:], "=")
		if strings.HasPrefix(a, "--") || slices.Contains(runLongFlags, name) {
			return nil, false, a
		}
		if (a[1] == 'T' || a[1] == 'M') && hasRunValue(args[i:]) {
			return nil, false, a[:2]
		}
		if runner.TakesArg(a) {
			i++
		}
	}
	return command, separated, ""
}

func hasRunValue(args []string) bool {
	a := args[0]
	if len(a) == 2 {
		return len(args) > 1 && !strings.HasPrefix(args[1], "-")
	}
	// Even -M64k is a valid SSH cluster. Reserve digits immediately after
	// -T and -M for values so a timeout or output limit cannot silently vanish.
	if a[2] >= '0' && a[2] <= '9' {
		return true
	}
	if j := runner.ArgOption(a); j > 0 {
		a = a[:j]
	}
	return strings.TrimLeft(a[2:], "46AaCfGgKkMNnqsTtVvXxYy") != ""
}

// blankCommand reports whether the remote command cmd is empty or only
// whitespace. ssh starts a login shell for an empty command and feeds it
// stdin, so sx must not pass one on.
func blankCommand(cmd []string) bool {
	return strings.TrimSpace(strings.Join(cmd, "")) == ""
}

func runCommand(ctx context.Context, t, preset, target string, args []string, timeout time.Duration, maxOut int64, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sx:", err)
		return failureCode(err)
	}
	s, err := app.Prepare(commandRequest(t, preset, target, args))
	if err != nil {
		return fail(err)
	}
	if err := app.CheckRun([]*app.Session{s}, false); err != nil {
		return fail(err)
	}
	interactive := stdinTerminal()
	if s.NeedsVault() {
		pw, err := vaultPasswords(ctx, t, s.PasswordHosts(), interactive)
		if err == nil {
			err = s.UsePasswordsContext(ctx, pw)
		}
		if err != nil && ctx.Err() == nil {
			return fail(err)
		}
	}
	h := hostContext(ctx, timeout, stdout, stderr)
	defer h.stop()
	stdout, stderr = h.streams(maxOut)
	out, errOut, done := capped(maxOut, stdout, stderr)
	code, err := s.Run(h.ctx, os.Stdin, out, errOut, interactive)
	if c := done(); c != "" {
		fmt.Fprintln(stderr, strings.Replace(c, "sx: ", "sx: "+s.Label()+": ", 1))
	}
	return h.commandExit(ctx, s.Label(), timeout, code, err, stderr)
}

func (h *hostOutput) commandExit(ctx context.Context, label string, timeout time.Duration, code int, err error, stderr io.Writer) int {
	if err := closedPipe(ctx); err != nil {
		fmt.Fprintln(h.stderr, "sx:", err)
		return 1
	}
	code, err = h.result(code, err)
	switch {
	case errors.Is(err, runner.ErrInterrupted), errors.Is(err, runner.ErrOutputInterrupted):
		fmt.Fprintln(stderr, "sx:", err)
	case errors.Is(err, runner.ErrTimeout):
		fmt.Fprintf(stderr, "sx: %s: timed out after %s\n", label, timeout)
	case err != nil:
		fmt.Fprintln(stderr, "sx:", err)
		return failureCode(err)
	}
	if h.writeErr != nil {
		fmt.Fprintln(h.stderr, "sx:", h.writeErr)
		return 1
	}
	return code
}

// vaultPasswords returns the stored passwords of hosts of tenant t, with
// the master password from SX_MASTER, else asked on the terminal.
func vaultPasswords(ctx context.Context, t string, hosts []string, interactive bool) (map[string]string, error) {
	return readPasswords(ctx, hosts, interactive, func(ctx context.Context, master string) (map[string]string, error) {
		return app.PasswordsContext(ctx, t, master, hosts)
	})
}

func readPasswords(ctx context.Context, hosts []string, interactive bool, load func(context.Context, string) (map[string]string, error)) (map[string]string, error) {
	switch {
	case ctx.Err() != nil:
		return nil, runner.ErrNotRun
	case masterEnv != "":
		pw, err := load(ctx, masterEnv)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", MasterEnv, err)
		}
		return pw, nil
	case !interactive:
		return nil, fmt.Errorf("%s needs the master password of the vault: run sx in a terminal or set %s", strings.Join(hosts, ", "), MasterEnv)
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	for attempt := 1; ; attempt++ {
		b, err := promptMaster(ctx, tty)
		if err != nil {
			return nil, err
		}
		master := string(b)
		clear(b)
		pw, err := load(ctx, master)
		if err == nil {
			return pw, nil
		}
		if !errors.Is(err, vault.ErrBadPassword) || attempt == app.MaxMasterAttempts {
			return nil, err
		}
		fmt.Fprintf(tty, "sx: wrong master password, attempts left: %d\n", app.MaxMasterAttempts-attempt)
	}
}

// Keep canonical input and ISIG so Ctrl+C cancels the run. A signal can
// flush a ready line before read, so the private tty must be nonblocking.
func promptMaster(ctx context.Context, tty *os.File) ([]byte, error) {
	fd := int(tty.Fd())
	old, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil, err
	}
	mode := *old
	mode.Lflag &^= unix.ECHO
	mode.Lflag |= unix.ICANON | unix.ISIG
	mode.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, setTermios, &mode); err != nil {
		return nil, err
	}
	defer fmt.Fprintln(tty)
	defer func() {
		if ctx.Err() != nil {
			// Discard any unfinished password before returning to the shell.
			if unix.IoctlSetTermios(fd, flushTermios, old) == nil {
				return
			}
		}
		unix.IoctlSetTermios(fd, setTermios, old)
	}()
	fmt.Fprint(tty, "sx: master password: ")
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 25)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n > 0 {
			b, err := term.ReadPassword(fd)
			if err != unix.EAGAIN && err != unix.EINTR {
				return b, err
			}
		}
	}
	return nil, ctx.Err()
}

func commandRequest(t, preset, target string, args []string) app.Request {
	return app.Request{Tenant: t, Preset: preset, Target: target, Args: args, SavedOnly: !app.ExplicitAddress(target)}
}
