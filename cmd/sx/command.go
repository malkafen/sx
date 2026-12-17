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

func runCommand(t, preset, target string, args []string, timeout time.Duration, maxOut int64, stdout, stderr io.Writer) int {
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
	s, err := app.Prepare(app.Request{Tenant: t, Preset: preset, Target: q, Args: args})
	if err != nil {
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
	s.Timeout = timeout
	out, errOut, done := capped(maxOut, stdout, stderr)
	code, err := s.Run(os.Stdin, out, errOut, interactive)
	if c := done(); c != "" {
		fmt.Fprintln(stderr, strings.Replace(c, "sx: ", "sx: "+s.Label()+": ", 1))
	}
	if errors.Is(err, runner.ErrTimeout) {
		fmt.Fprintf(stderr, "sx: %s: timed out after %s\n", s.Label(), timeout)
		return code
	}
	if err != nil {
		return fail(err)
	}
	return code
}

// vaultPasswords returns the stored passwords of hosts of tenant t, with
// the master password from SX_MASTER, else asked on the terminal.
func vaultPasswords(t string, hosts []string, interactive bool) (map[string]string, error) {
	switch {
	case masterEnv != "":
		pw, err := app.Passwords(t, masterEnv, hosts)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", MasterEnv, err)
		}
		return pw, nil
	case !interactive:
		return nil, fmt.Errorf("%s needs the master password of the vault: run sx in a terminal or set %s", strings.Join(hosts, ", "), MasterEnv)
	}
	return askPasswords(t, hosts)
}

func askPasswords(t string, hosts []string) (map[string]string, error) {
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
		pw, err := app.Passwords(t, string(b), hosts)
		if err == nil {
			return pw, nil
		}
		if !errors.Is(err, vault.ErrBadPassword) || attempt == app.MaxMasterAttempts {
			return nil, err
		}
		fmt.Fprintf(tty, "sx: wrong master password, attempts left: %d\n", app.MaxMasterAttempts-attempt)
	}
}
