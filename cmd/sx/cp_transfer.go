package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/transfer"
)

func (c *copyCommand) transfer(ctx context.Context, tenant string, streams runStreams, diag runDiagnostics) int {
	r := app.Request{Tenant: tenant, Target: c.host, Preset: c.preset}
	batch, err := app.PrepareCopies(ctx, r, c.sel, c.dryRun)
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	remote := c.file.Source
	if c.file.Upload {
		remote = c.file.Target
	}
	if err := batch.Check(c.file.Upload, remote, c.staged()); err != nil {
		return diag.fail("prepare_failed", err)
	}
	if c.dryRun {
		if err := c.preview(tenant, batch, streams.stdout); err != nil {
			fmt.Fprintln(streams.stderr, "sx:", err)
			return 1
		}
		return 0
	}
	return c.executeCopies(ctx, batch, streams, diag)
}

func (c *copyCommand) executeCopies(ctx context.Context, batch *app.CopyBatch, streams runStreams, diag runDiagnostics) int {
	interactive := stdinTerminal()
	var err error
	var pw map[string]string
	if len(batch.Need) > 0 {
		pw, err = readPasswords(ctx, batch.Need, interactive, batch.Passwords)
		if err != nil && ctx.Err() == nil {
			if masterEnv == "" && !interactive {
				return diag.fail("vault_locked", err)
			}
			return diag.fail("vault_error", err)
		}
	}
	if ctx.Err() != nil {
		return diag.fail(errKindNotRun, runner.ErrNotRun)
	}
	remove, err := batch.Snapshot()
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	defer remove()
	opts := app.TransferOptions{Passwords: pw, Interactive: interactive && !c.sel.Active()}
	results := c.copyAll(ctx, batch.Sessions, streams, opts)
	return c.reportCopies(results, streams)
}

func (c *copyCommand) direction() string {
	if c.file.Upload {
		return "upload"
	}
	return "download"
}

type copyPreview struct {
	Tenant    string      `json:"tenant"`
	Direction string      `json:"direction"`
	Source    string      `json:"source"`
	Target    string      `json:"target"`
	Count     int         `json:"count"`
	Hosts     []app.Route `json:"hosts"`
	Atomic    bool        `json:"atomic"`
	Verify    bool        `json:"verify"`
	NoClobber bool        `json:"no_clobber"`
	Backup    bool        `json:"backup"`
	Preserve  bool        `json:"preserve"`
}

func (c *copyCommand) preview(tenant string, batch *app.CopyBatch, out io.Writer) error {
	f := c.file
	p := copyPreview{
		Tenant: tenant, Direction: c.direction(), Source: f.Source, Target: f.Target, Count: len(batch.Sessions),
		Atomic: c.staged(), Verify: f.Verify, NoClobber: f.NoClobber, Backup: f.Backup, Preserve: f.Preserve,
	}
	for _, s := range batch.Sessions {
		p.Hosts = append(p.Hosts, s.Route())
	}
	if c.asJSON {
		return json.NewEncoder(out).Encode(p)
	}
	if _, err := fmt.Fprintf(out, "%s: %s %q -> %q (%d hosts)\n", tenant, p.Direction, f.Source, f.Target, p.Count); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "atomic=%t verify=%t no-clobber=%t backup=%t preserve=%t\n", p.Atomic, p.Verify, p.NoClobber, p.Backup, p.Preserve); err != nil {
		return err
	}
	for _, route := range p.Hosts {
		if _, err := fmt.Fprintf(out, "%s  vault=%t\n", previewRoute(route), route.NeedsVault); err != nil {
			return err
		}
	}
	return nil
}

type copyResult struct {
	Host      string `json:"host"`
	Direction string `json:"direction"`
	Source    string `json:"source"`
	transfer.Result
	Exit       int    `json:"exit"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
	ErrorKind  string `json:"error_kind,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	TimedOut   bool   `json:"timed_out,omitempty"`
}

func (c *copyCommand) copyAll(ctx context.Context, jobs []*app.CopySession, streams runStreams, opts app.TransferOptions) []copyResult {
	results := make([]copyResult, len(jobs))
	sem := make(chan struct{}, min(len(jobs), c.parallel))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, s := range jobs {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			h := hostContext(ctx, time.Duration(c.timeout), streams.stdout, streams.stderr)
			defer h.stop()
			f := c.file
			if c.progress {
				f.Progress = func(done, total int64) error {
					mu.Lock()
					defer mu.Unlock()
					_, err := fmt.Fprintf(h.stderr, "%s | %s %d/%d bytes\n", s.Label(), c.direction(), done, total)
					return err
				}
			}
			r := &results[i]
			r.Host, r.Direction, r.Source, r.Target = s.Label(), c.direction(), f.Source, f.Target
			r.copy(h, s, f, opts)
		})
	}
	wg.Wait()
	return results
}

func (r *copyResult) copy(h *hostOutput, s *app.CopySession, f transfer.File, opts app.TransferOptions) {
	var diagnostic bytes.Buffer
	w := &capWriter{w: &diagnostic, left: 4096}
	opts.Stderr = w
	start := time.Now()
	code, err := s.Transfer(h.ctx, f, &r.Result, opts)
	r.DurationMs = time.Since(start).Milliseconds()
	w.close()
	r.Stderr = diagnostic.String()
	r.Exit, err = h.result(code, err)
	if err == nil {
		return
	}
	if r.Stage == "" {
		r.Stage = "ssh"
	}
	r.ErrorKind, r.Error = "copy_failed", err.Error()
	switch {
	case errors.Is(err, runner.ErrTimeout), h.ctx.Err() == context.DeadlineExceeded:
		r.Exit, r.ErrorKind, r.TimedOut = runner.ExitTimeout, "timeout", true
		r.Error = fmt.Sprintf("timed out after %s", h.timeout)
	case errors.Is(err, runner.ErrNotRun):
		r.Exit, r.ErrorKind = exitNotRun, errKindNotRun
	case h.ctx.Err() != nil:
		r.ErrorKind = "interrupted"
	case code == 255:
		r.ErrorKind = "ssh_error"
	}
}

func (c *copyCommand) reportCopies(results []copyResult, streams runStreams) int {
	if c.asJSON {
		if err := json.NewEncoder(streams.stdout).Encode(results); err != nil {
			fmt.Fprintln(streams.stderr, "sx:", err)
			return 1
		}
	}
	code := 0
	for _, r := range results {
		if !c.asJSON {
			if err := r.report(streams); err != nil {
				return 1
			}
		}
		if r.Exit != 0 {
			code = r.Exit
			if c.sel.Active() {
				code = 1
			}
		}
	}
	return code
}

func (r copyResult) report(streams runStreams) error {
	if r.TimedOut {
		if p, ok := streams.stderr.(*pipeWriter); ok {
			p.stopWaiting()
		}
	}
	if r.Stderr != "" {
		if _, err := fmt.Fprintf(streams.stderr, "%s | %s", r.Host, r.Stderr); err != nil {
			return err
		}
	}
	if err := r.paths(streams); err != nil {
		return err
	}
	if r.Error != "" {
		_, err := fmt.Fprintf(streams.stderr, "sx: %s: %s: %s\n", r.Host, r.Stage, r.Error)
		return err
	}
	digest := ""
	if r.Verified {
		digest = " sha256=" + r.SHA256
	}
	_, err := fmt.Fprintf(streams.stdout, "%s | %s %q -> %q (%d bytes)%s\n", r.Host, r.Direction, r.Source, r.Target, r.Bytes, digest)
	return err
}

func (r copyResult) paths(streams runStreams) error {
	if r.Temporary != "" {
		if _, err := fmt.Fprintf(streams.stderr, "%s | check temporary file %q\n", r.Host, r.Temporary); err != nil {
			return err
		}
	}
	if r.Backup != "" {
		_, err := fmt.Fprintf(streams.stdout, "%s | backup %q\n", r.Host, r.Backup)
		return err
	}
	return nil
}
