package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
)

func (c *copyCommand) copyGroup(ctx context.Context, tenant string, streams runStreams) int {
	remotes, msg := c.groupPaths()
	if msg != "" {
		return copyUsageError(streams.stderr, msg)
	}
	diag := runDiagnostics{Writer: streams.stderr}
	plan, err := c.prepareUploadGroup(ctx, tenant)
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	jobs, need, err := c.prepareUploads(plan, remotes)
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	if c.dryRun {
		return c.writeReport(ctx, streams.stdout, c.previewGroup)
	}
	if len(need) > 0 {
		if code := plan.loadPasswords(ctx, tenant, need, diag); code != 0 {
			return code
		}
	}
	if ctx.Err() != nil {
		if c.result != nil {
			c.result.interrupted = true
		}
		return diag.fail("interrupted", runner.ErrNotRun)
	}
	remove, err := plan.snapshot()
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	defer remove()
	return c.uploadAll(ctx, jobs, plan.passwords, streams.stdout)
}

func (c copyCommand) prepareUploadGroup(ctx context.Context, tenant string) (*runPlan, error) {
	if c.dryRun {
		return c.prepareRun(ctx, tenant)
	}
	jobs, snapshot, err := app.PrepareCopyGroup(ctx, tenant, c.preset, c.sel)
	if err != nil {
		return nil, err
	}
	return &runPlan{jobs: jobs, snapshot: snapshot}, nil
}

func (c copyCommand) groupPaths() ([]copyRemote, string) {
	if len(c.rest) != 2 || c.recursive || c.rest[1] == "" {
		return nil, "selection needs one file and one target path"
	}
	if remoteRe.MatchString(c.rest[0]) || remoteRe.MatchString(c.rest[1]) {
		return nil, "omit host names from paths with a selection"
	}
	remotes := []copyRemote{{1, c.rest[1]}}
	return remotes, c.validateFile(remotes)
}

func (c *copyCommand) prepareUploads(plan *runPlan, remotes []copyRemote) ([]copyJob, []string, error) {
	jobs := make([]copyJob, len(plan.jobs))
	c.results = make([]copyResult, len(jobs))
	for i, p := range plan.jobs {
		c.results[i] = copyResult{Host: p.Host, Direction: "upload", Stage: "prepare",
			copyStatus: copyStatus{Status: "not_run", Exit: exitNotRun}}
	}
	var need []string
	for i, p := range plan.jobs {
		s := &app.CopySession{Session: p.Session}
		if err := c.checkUpload(s, p.Err, remotes); err != nil {
			c.results[i].finish(failureCode(err), false)
			return nil, nil, err
		}
		if s.NeedsVault() {
			need = append(need, s.PasswordHosts()...)
		}
		jobs[i] = copyJob{copyCommand: *c, session: s, remotes: remotes}
		jobs[i].rest = slices.Clone(c.rest)
		jobs[i].result = &c.results[i]
	}
	return jobs, need, c.checkLocal("upload")
}

func (c *copyCommand) checkUpload(s *app.CopySession, err error, remotes []copyRemote) error {
	if err != nil {
		return err
	}
	if err := s.CheckCopyCount(len(c.results)); err != nil {
		return err
	}
	return c.checkPolicy(s, remotes)
}

func (c *copyCommand) previewGroup(out io.Writer) int {
	for i := range c.results {
		r := &c.results[i]
		r.finish(0, true)
		if _, err := fmt.Fprintf(out, "%s upload: %q -> %q\n", r.Host, c.rest[0], c.rest[1]); err != nil {
			return 1
		}
	}
	return 0
}

func (c *copyCommand) uploadAll(ctx context.Context, jobs []copyJob, pw map[string]string, out io.Writer) int {
	c.transferGroup(ctx, jobs, pw)
	if c.asJSON {
		c.result.Stage = c.groupStage()
	}
	return c.writeReport(ctx, out, c.groupStatus)
}

func (c copyCommand) groupStage() string {
	stage := "transfer"
	for _, r := range c.results {
		if r.Exit == 0 {
			continue
		}
		if r.ErrorKind != "progress_failed" {
			return "transfer"
		}
		stage = "progress"
	}
	return stage
}

func (c copyCommand) groupStatus(out io.Writer) int {
	code := 0
	for _, r := range c.results {
		status := r.Status
		if r.ErrorKind != "" {
			status = r.ErrorKind
		}
		_, err := fmt.Fprintf(out, "%s %s (exit %d)\n", r.Host, status, r.Exit)
		if err != nil {
			return 1
		}
		if r.Exit != 0 {
			code = 1
		}
	}
	return code
}

func (c copyCommand) checkParallel(fs *flag.FlagSet) string {
	if c.parallel < 1 {
		return "-P needs a number from 1"
	}
	var msg string
	fs.Visit(func(f *flag.Flag) {
		if !c.sel.Active() && (f.Name == "P" || f.Name == "parallel") {
			msg = "-P needs -g, --hosts or --regex"
		}
	})
	return msg
}

func (c copyCommand) transferGroup(ctx context.Context, jobs []copyJob, pw map[string]string) {
	var wg sync.WaitGroup
	queue := make(chan copyJob)
	for range min(c.parallel, len(jobs)) {
		wg.Go(func() {
			for job := range queue {
				if ctx.Err() == nil {
					job.passwords = pw
					job.result.finish(job.execute(ctx, io.Discard, io.Discard), false)
				}
			}
		})
	}
	progress := c.progressOut
	if _, pipe := progress.(*pipeWriter); c.progress && !pipe {
		progress = &sharedProgress{out: progress}
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		job.progressOut = progress
		queue <- job
	}
	close(queue)
	wg.Wait()
}
