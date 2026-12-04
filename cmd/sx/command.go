package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/vault"
)

// exitNotRun is the exit code when sx fails before ssh runs, so it differs
// from the remote command's codes and ssh's 255 in most cases.
const exitNotRun = 2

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

// runCommand runs the remote command of target in tenant t and returns its
// exit code.
func runCommand(t, target string, args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sx:", err)
		return exitNotRun
	}
	hosts, err := app.Hosts(t)
	if err != nil {
		return fail(err)
	}
	q, names := app.ResolveTarget(target, "", hosts)
	if len(names) > 1 {
		return fail(fmt.Errorf("%d hosts match %q: %s", len(names), target, strings.Join(names, ", ")))
	}
	s, err := app.Prepare(app.Request{Tenant: t, Target: q, Args: args})
	if err != nil {
		return fail(err)
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if s.NeedsVault() {
		switch {
		case masterEnv != "":
			pw, err := app.Passwords(t, masterEnv, s.PasswordHosts())
			if err == nil {
				err = s.UsePasswords(pw)
			}
			if err != nil {
				return fail(fmt.Errorf("%s: %w", MasterEnv, err))
			}
		case !interactive:
			return fail(fmt.Errorf("%s needs the master password of the vault: run sx in a terminal or set %s", strings.Join(s.PasswordHosts(), ", "), MasterEnv))
		default:
			if err := unlock(s, t); err != nil {
				return fail(err)
			}
		}
	}
	code, err := s.Run(os.Stdin, stdout, stderr, interactive)
	if err != nil {
		return fail(err)
	}
	return code
}

// unlock asks the master password on the terminal and hands the stored
// passwords of the session's hosts to it.
func unlock(s *app.Session, t string) error {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer tty.Close()
	for attempt := 1; ; attempt++ {
		fmt.Fprint(tty, "sx: master password: ")
		b, err := term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
		if err != nil {
			return err
		}
		pw, err := app.Passwords(t, string(b), s.PasswordHosts())
		if err == nil {
			return s.UsePasswords(pw)
		}
		if !errors.Is(err, vault.ErrBadPassword) || attempt == app.MaxMasterAttempts {
			return err
		}
		fmt.Fprintf(tty, "sx: wrong master password, attempts left: %d\n", app.MaxMasterAttempts-attempt)
	}
}
