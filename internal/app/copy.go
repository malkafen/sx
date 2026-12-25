package app

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// SCPProg is the scp binary; replaced in tests.
var SCPProg = "scp"

// CopySession holds a saved host and the inventory used to resolve it.
type CopySession struct {
	*Session
	hosts *config.HostsFile
}

// PrepareCopy resolves one saved host without starting scp or opening the vault.
func PrepareCopy(t, preset, host string) (*CopySession, error) {
	f, err := sshconfig.SyncTenant(t)
	if err != nil {
		return nil, err
	}
	r := Request{Tenant: t, Preset: preset, Target: host, SavedOnly: true}
	s, err := prepare(r, f, func() ([]string, error) { return nil, nil })
	if err != nil {
		return nil, err
	}
	return &CopySession{Session: s, hosts: f}, nil
}

// RemotePath is path on the session's host as an scp operand.
func (s *CopySession) RemotePath(path string) string { return s.dest() + ":" + path }

// Copy runs scp with one configuration for password prompts, probes and all operands.
func (s *CopySession) Copy(ctx context.Context, args []string, pw map[string]string, stdout, stderr io.Writer, interactive bool) (int, error) {
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	path, remove, err := sshconfig.Snapshot(s.req.Tenant, s.hosts)
	if err != nil {
		return 1, err
	}
	defer remove()
	s.base = []string{"-F", path}
	if err := s.UsePasswordsContext(ctx, pw); err != nil {
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return runner.ExitTimeout, runner.ErrTimeout
		case context.Canceled:
			return 1, runner.ErrNotRun
		}
		return 1, err
	}
	dest := append(slices.Clone(s.opts), s.dest())
	opts, _, _ := connectionArgs(ctx, s.base, dest)
	opts = append(opts, s.opts...)
	code, err := s.exec(ctx, execSpec{
		prog: SCPProg, op: "scp", args: append(opts, args...),
		stdout: stdout, stderr: stderr, interactive: interactive,
	})
	if errors.Is(err, runner.ErrInterrupted) {
		return code, nil
	}
	return code, err
}
