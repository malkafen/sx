package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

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

// hasCommand reports whether the arguments after the target end in a remote
// command: then sx runs it once without the TUI.
func hasCommand(args []string) bool {
	_, cmd := runner.SplitSSHArgs(args)
	return len(cmd) > 0
}

// blankCommand reports whether the remote command cmd is empty or only
// whitespace. ssh starts a login shell for an empty command and feeds it
// stdin, so sx must not pass one on.
func blankCommand(cmd []string) bool {
	return strings.TrimSpace(strings.Join(cmd, "")) == ""
}

// commandError checks the arguments after the target: a -- that ends the
// ssh options needs a command after it, and the command must not be blank.
// An operand of an ssh option, as in -l --, is not a separator.
func commandError(args []string) string {
	opts, cmd := runner.SplitSSHArgs(args)
	switch {
	case len(cmd) > 0 && blankCommand(cmd):
		return "the command is empty"
	case len(cmd) == 0 && len(opts) < len(args):
		return "a command is needed after --"
	}
	return ""
}

func runCommand(t, preset, target string, args []string, timeout time.Duration, maxOut int64, stdout, stderr io.Writer) int {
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
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if s.NeedsVault() {
		pw, err := vaultPasswords(t, s.PasswordHosts(), interactive)
		if err == nil {
			err = s.UsePasswords(pw)
		}
		if err != nil {
			return fail(err)
		}
	}
	ctx, stdout, stderr, stop := runContext(stdout, stderr)
	defer stop()
	h := hostContext(ctx, timeout, stdout, stderr)
	defer h.stop()
	stdout, stderr = h.streams(maxOut)
	out, errOut, done := capped(maxOut, stdout, stderr)
	code, err := s.Run(h.ctx, os.Stdin, out, errOut, interactive)
	if c := done(); c != "" {
		fmt.Fprintln(stderr, strings.Replace(c, "sx: ", "sx: "+s.Label()+": ", 1))
	}
	if err := closedPipe(ctx); err != nil {
		fmt.Fprintln(h.stderr, "sx:", err)
		return 1
	}
	code, err = h.result(code, err)
	switch {
	case errors.Is(err, runner.ErrOutputInterrupted):
		fmt.Fprintln(stderr, "sx:", err)
	case errors.Is(err, runner.ErrTimeout):
		fmt.Fprintf(stderr, "sx: %s: timed out after %s\n", s.Label(), timeout)
	case err != nil:
		return fail(err)
	}
	if h.writeErr != nil {
		fmt.Fprintln(h.stderr, "sx:", h.writeErr)
		return 1
	}
	return code
}

// vaultPasswords returns the stored passwords of hosts of tenant t, with
// the master password from SX_MASTER, else asked on the terminal.
func vaultPasswords(t string, hosts []string, interactive bool) (map[string]string, error) {
	return readPasswords(hosts, interactive, func(master string) (map[string]string, error) {
		return app.Passwords(t, master, hosts)
	})
}

func readPasswords(hosts []string, interactive bool, load func(string) (map[string]string, error)) (map[string]string, error) {
	switch {
	case masterEnv != "":
		pw, err := load(masterEnv)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", MasterEnv, err)
		}
		return pw, nil
	case !interactive:
		return nil, fmt.Errorf("%s needs the master password of the vault: run sx in a terminal or set %s", strings.Join(hosts, ", "), MasterEnv)
	}

	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	for attempt := 1; ; attempt++ {
		fmt.Fprint(tty, "sx: master password: ")
		b, err := term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
		if err != nil {
			return nil, err
		}
		pw, err := load(string(b))
		if err == nil {
			return pw, nil
		}
		if !errors.Is(err, vault.ErrBadPassword) || attempt == app.MaxMasterAttempts {
			return nil, err
		}
		fmt.Fprintf(tty, "sx: wrong master password, attempts left: %d\n", app.MaxMasterAttempts-attempt)
	}
}

func commandRequest(t, preset, target string, args []string) app.Request {
	return app.Request{Tenant: t, Preset: preset, Target: target, Args: args, SavedOnly: !app.ExplicitAddress(target)}
}
