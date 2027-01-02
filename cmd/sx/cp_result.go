package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
)

type copyStatus struct {
	Status    string `json:"status"`
	Exit      int    `json:"exit"`
	ErrorKind string `json:"error_kind,omitempty"`
}

type copyResult struct {
	copyStatus
	Host        string `json:"host"`
	Direction   string `json:"direction"`
	Stage       string `json:"stage"`
	TimedOut    bool   `json:"timed_out"`
	interrupted bool
}

type copyReport struct {
	copyStatus
	DryRun bool         `json:"dry_run"`
	Hosts  []copyResult `json:"hosts"`
}

func (r *copyResult) finish(code int, dry bool) {
	if r.Stage == "" {
		r.Stage = "prepare"
	}
	r.Exit = code
	r.Status = "ok"
	if code != 0 {
		r.Status, r.ErrorKind = "failed", r.failure()
	} else if dry {
		r.Status = "planned"
	}
}

func (c copyCommand) writeReport(ctx context.Context, out io.Writer, write func(io.Writer) int) int {
	h := hostContext(ctx, time.Duration(c.timeout), out, io.Discard)
	defer h.stop()
	code := write(h.stdout)
	if h.failed.Load() {
		return 1
	}
	return code
}

func (c copyCommand) reportCopy(out io.Writer, code int) int {
	r := c.result
	r.finish(code, c.dryRun)
	report := copyReport{r.copyStatus, c.dryRun, append([]copyResult{}, c.results...)}
	if r.Host != "" {
		report.Hosts = append(report.Hosts, *r)
	}
	if err := json.NewEncoder(out).Encode(report); err != nil {
		return 1
	}
	return code
}

func (r copyResult) failure() string {
	switch {
	case r.Stage == "commit":
		return "commit_unknown"
	case r.TimedOut:
		return "timeout"
	case r.Stage == "progress":
		return "progress_failed"
	case r.interrupted:
		return "interrupted"
	case r.Stage == "backup":
		return "backup_failed"
	case r.Stage == "create":
		return "no_clobber"
	case r.Stage == "verify":
		return "verification_failed"
	case r.Stage == "transfer":
		return "transfer_failed"
	}
	return r.prepareFailure()
}

func (r copyResult) prepareFailure() string {
	switch r.Exit {
	case exitUsage:
		return "usage"
	case exitDenied:
		return "policy_denied"
	}
	return "prepare_failed"
}

func (r *copyResult) classify(ctx context.Context, err error) {
	r.TimedOut = errors.Is(err, runner.ErrTimeout)
	r.interrupted = ctx.Err() != nil
	r.classifyStage(err)
}

func (r *copyResult) classifyStage(err error) {
	switch {
	case errors.Is(err, app.ErrBackup):
		r.Stage = "backup"
	case errors.Is(err, app.ErrNoClobber):
		r.Stage = "create"
	case errors.Is(err, app.ErrVerification):
		r.Stage = "verify"
	case errors.Is(err, app.ErrCommitUnknown):
		r.Stage = "commit"
	}
}
