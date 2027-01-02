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
func PrepareCopy(ctx context.Context, t, preset, host string) (*CopySession, error) {
	f, err := sshconfig.SyncTenant(ctx, t)
	if err != nil {
		return nil, err
	}
	return prepareCopy(t, preset, host, f)
}

// PreviewCopy resolves a saved host without refreshing aliases or invoking SSH.
func PreviewCopy(t, preset, host string) (*CopySession, error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, err
	}
	return prepareCopy(t, preset, host, f)
}

func prepareCopy(t, preset, host string, f *config.HostsFile) (*CopySession, error) {
	r := Request{Tenant: t, Preset: preset, Target: host, SavedOnly: true}
	s, err := prepare(r, f, nil)
	if err != nil {
		return nil, err
	}
	return &CopySession{Session: s, hosts: f}, nil
}

// RemotePath is path on the session's host as an scp operand.
func (s *CopySession) RemotePath(path string) string { return s.dest() + ":" + path }

// CopyOptions sets the scp output streams and whether terminal prompts are allowed.
type CopyOptions struct {
	Stdout, Stderr io.Writer
	Interactive    bool
}

// Copy runs scp with one configuration for password prompts, probes and all operands.
func (s *CopySession) Copy(ctx context.Context, args []string, pw map[string]string, o CopyOptions) (int, error) {
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	path, remove, err := sshconfig.Snapshot(s.req.Tenant, s.hosts, s.aliases...)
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
		stdout: o.Stdout, stderr: o.Stderr, interactive: o.Interactive,
	})
	if errors.Is(err, runner.ErrInterrupted) {
		return code, nil
	}
	return code, err
}
