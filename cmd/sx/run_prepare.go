package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/sshconfig"
)

// A redirected stdin can block until the process exits. On cancellation
// resolve the targets without a script so each gets its normal not_run result.
func readScript(ctx context.Context, stdin io.Reader) ([]byte, error) {
	const limit = 8 << 20
	var input []byte
	var err error
	done := make(chan struct{})
	go func() {
		input, err = io.ReadAll(io.LimitReader(stdin, limit+1))
		close(done)
	}()
	select {
	case <-ctx.Done():
		return nil, nil
	case <-done:
		if err != nil {
			return nil, fmt.Errorf("read script: %w", err)
		}
		if len(input) == 0 || len(input) > limit {
			return nil, errors.New("script must be 1 byte to 8 MiB")
		}
		return input, nil
	}
}

type tenantOptions struct {
	createGlobal bool
	syncMissing  bool
}

func commandTenant(ctx context.Context, flagT string, opts tenantOptions, diag runDiagnostics) (string, int) {
	t, warning := config.RecordedTenant()
	if flagT != "" {
		if err := config.ValidateTenant(flagT); err != nil {
			fmt.Fprintln(diag, "sx:", err)
			return "", exitUsage
		}
		t = flagT
	} else if t == "" {
		return "", diag.fail("tenant_error", fmt.Errorf("%w, use -t", warning))
	}
	return opts.ensure(ctx, t, flagT, warning, diag)
}

func (opts tenantOptions) ensure(ctx context.Context, t, flagT string, warning error, diag runDiagnostics) (string, int) {
	var err error
	if t != config.DefaultTenant || opts.createGlobal {
		err = config.EnsureTenant(t)
	}
	if warning != nil && (flagT != "" || err == nil) {
		fmt.Fprintln(diag, "sx:", warning)
	}
	if err != nil {
		if opts.syncMissing && errors.Is(err, config.ErrNotFound) {
			_ = sshconfig.SyncContext(ctx)
		}
		if flagT == "" {
			err = fmt.Errorf("%w, use -t", err)
		}
		return "", diag.fail("tenant_error", err)
	}
	return t, 0
}

type runPlan struct {
	jobs      []app.Prepared
	passwords map[string]string
	snapshot  func() (func(), error)
}

// runJobs prepares the sessions: the selected hosts, else the target
// in rest[0] with its ssh options, and checks the policy for all of them. A
// script runs without a pty.
func runJobs(ctx context.Context, t, preset string, sel app.Selection, rest, command []string, script bool, diag runDiagnostics) (*runPlan, int) {
	plan, err := prepareRun(ctx, t, preset, sel, rest, command)
	if err != nil {
		return nil, diag.fail("prepare_failed", err)
	}
	need, err := plan.setupSessions(script)
	if err != nil {
		return nil, diag.fail("prepare_failed", err)
	}
	if len(need) > 0 && ctx.Err() == nil {
		if code := plan.loadPasswords(ctx, t, need, diag); code != 0 {
			return nil, code
		}
	}
	return plan, 0
}

func prepareRun(ctx context.Context, t, preset string, sel app.Selection, rest, command []string) (*runPlan, error) {
	plan := &runPlan{}
	if !sel.Active() {
		s, err := app.PrepareContext(ctx, commandRequest(t, preset, rest[0], rest[1:]))
		if err != nil {
			return nil, err
		}
		plan.jobs = []app.Prepared{{Host: s.Label(), Session: s}}
	} else {
		var err error
		plan.jobs, plan.snapshot, err = app.PrepareGroup(t, preset, sel, command)
		if err != nil {
			return nil, err
		}
	}
	return plan, nil
}

func (plan *runPlan) setupSessions(script bool) ([]string, error) {
	var need []string
	sessions := make([]*app.Session, 0, len(plan.jobs))
	for _, j := range plan.jobs {
		if j.Err != nil {
			return nil, fmt.Errorf("%s: %w", j.Host, j.Err)
		}
		if j.Session != nil {
			j.Session.NoTTY = script
		}
		sessions = append(sessions, j.Session)
		if j.Session.NeedsVault() {
			need = append(need, j.Session.PasswordHosts()...)
		}
	}
	if err := app.CheckRun(sessions, script); err != nil {
		return nil, err
	}
	return need, nil
}

func (plan *runPlan) loadPasswords(ctx context.Context, t string, need []string, diag runDiagnostics) int {
	slices.Sort(need)
	interactive := stdinTerminal()
	need = slices.Compact(need)
	load := func(ctx context.Context, master string) (map[string]string, error) {
		return app.PasswordsContext(ctx, t, master, need)
	}
	if plan.snapshot == nil {
		load = plan.jobs[0].Session.Passwords
	}
	pw, err := readPasswords(ctx, need, interactive, load)
	if err != nil && ctx.Err() == nil {
		if masterEnv == "" && !interactive {
			return diag.fail("vault_locked", err)
		}
		return diag.fail("vault_error", err)
	}
	plan.passwords = pw
	return 0
}
