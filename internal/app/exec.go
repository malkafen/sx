package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/runner"
)

// SSHProg is the ssh binary; replaced in tests.
var SSHProg = "ssh"

// Run runs the remote command without the TUI on the caller's stdin, stdout
// and stderr and returns ssh's exit code. ssh questions go to the terminal;
// without one (interactive false) they are refused, so nothing waits for an
// answer. A new address is not saved. ctx is a runner.SignalContext.
func (s *Session) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, interactive bool) (int, error) {
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	dest := append([]string{}, s.opts...)
	if s.NoTTY {
		dest = append(dest, "-T")
	}
	dest = append(dest, "--", s.dest())
	base, removeConfig, err := s.connectionConfig(ctx)
	if err != nil {
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return runner.ExitTimeout, runner.ErrTimeout
		case context.Canceled:
			return 1, runner.ErrNotRun
		}
		return 1, err
	}
	defer removeConfig()
	args, _, _ := connectionArgs(ctx, base, dest)
	args = append(args, dest...)
	return s.exec(ctx, execSpec{
		prog: SSHProg, op: "ssh", args: append(args, s.command...),
		stdin: stdin, stdout: stdout, stderr: stderr, interactive: interactive,
	})
}

func connectionArgs(ctx context.Context, base, dest []string) ([]string, runner.GInfo, bool) {
	args := slices.Clone(base)
	info, ok := runner.ProbeG(ctx, SSHProg, append(args, dest...))
	if ok && !info.ConnectTimeout {
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", runner.DefaultConnectTimeout))
	}
	if ok && !info.ServerAlive {
		args = append(args, "-o", fmt.Sprintf("ServerAliveInterval=%d", runner.DefaultServerAliveInterval))
	}
	return args, info, ok
}

type execSpec struct {
	prog, op       string
	args           []string
	stdin          io.Reader
	stdout, stderr io.Writer
	interactive    bool
}

// exec runs prog with the session's stored passwords through askpass and
// records the use of a saved host as op.
func (s *Session) exec(ctx context.Context, cmd execSpec) (int, error) {
	started := time.Now()
	spec := s.commandSpec(cmd)
	code, err := runner.Exec(ctx, spec, cmd.stdin, cmd.stdout, cmd.stderr)
	s.clearCredentials()
	if s.Host != "" && (err == nil || errors.Is(err, runner.ErrTimeout) ||
		errors.Is(err, runner.ErrInterrupted) || errors.Is(err, runner.ErrOutputInterrupted)) {
		s.record(history.Record{
			Host: s.Host, Op: cmd.op, DurationMs: time.Since(started).Milliseconds(), Exit: code,
		})
	}
	return code, err
}

func (s *Session) clearCredentials() {
	for i := range s.creds {
		s.creds[i].Password = ""
	}
	s.creds = nil
}

func (s *Session) commandSpec(cmd execSpec) runner.Spec {
	var ask askpass.AskFunc
	if !cmd.interactive {
		ask = func(askpass.Prompt) (string, bool, bool) { return "", false, true }
	}
	return runner.Spec{Prog: cmd.prog, Args: cmd.args, Creds: s.creds, Ask: ask}
}
