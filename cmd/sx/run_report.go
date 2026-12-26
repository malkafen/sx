package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/malkafen/sx/internal/app"
)

func (o *runOptions) runPrepared(ctx context.Context, jobs []app.Prepared, input []byte, stdin io.Reader, stdout, stderr io.Writer) int {
	var emit func(*runResult)
	var emitErr error
	capture := o.asJSON || o.ndjson || o.diff || o.compact
	if o.ndjson || (o.compact && !o.asJSON && !o.diff && !o.mode.summary) {
		emit = o.emitter(stdout, stderr, &emitErr)
	}
	results := o.runAll(ctx, jobs, input, stdin, capture, emit, stdout, stderr)
	emitErr = o.writeResults(stdout, stderr, results, emitErr)
	pipeErr := closedPipe(ctx)
	interrupted := ctx.Err() != nil && pipeErr == nil
	emitErr = finishWrites(stderr, results, capture, emitErr)
	return o.runExit(stderr, results, interrupted, cmp.Or(emitErr, pipeErr))
}

func (o *runOptions) emitter(stdout, stderr io.Writer, emitErr *error) func(*runResult) {
	var mu sync.Mutex
	return func(r *runResult) {
		mu.Lock()
		defer mu.Unlock()
		if !o.ndjson && (*emitErr == nil || r.ErrorKind != errKindNotRun) {
			*emitErr = cmp.Or(*emitErr, writeCaptured(stdout, stderr, r, o.mode.tail == 0))
		} else if *emitErr == nil {
			*emitErr = writeJSONResult(stdout, r, false)
			if *emitErr == nil {
				_, *emitErr = io.WriteString(stdout, "\n")
			}
		}
		r.outData, r.errData = nil, nil
	}
}

func (o *runOptions) writeResults(stdout, stderr io.Writer, results []runResult, emitErr error) error {
	shown := results
	if o.mode.onlyFailed && (o.asJSON || o.diff) {
		shown = slices.DeleteFunc(slices.Clone(results), func(r runResult) bool { return r.Exit == 0 })
	}
	if o.mode.summary {
		return writeSummary(stdout, results, o.asJSON)
	}
	if o.diff {
		return writeDiff(stdout, stderr, shown, o.asJSON)
	}
	if o.asJSON {
		return writeJSONResults(stdout, shown)
	}
	return emitErr
}

func finishWrites(stderr io.Writer, results []runResult, capture bool, emitErr error) error {
	for _, r := range results {
		if p, ok := stderr.(*pipeWriter); ok && r.TimedOut && !capture {
			// A full stderr must not restart the wait for the failure summary.
			if p.tty {
				time.AfterFunc(100*time.Millisecond, p.stopWaiting)
			} else {
				p.stopWaiting()
			}
		}
		if emitErr == nil {
			emitErr = r.writeErr
		}
	}
	return emitErr
}

func (o *runOptions) runExit(stderr io.Writer, results []runResult, interrupted bool, emitErr error) int {
	stderr = terminalReport(stderr)
	code := 0
	if emitErr != nil {
		fmt.Fprintln(stderr, "sx:", emitErr)
		code = 1
	}
	if !o.sel.Active() {
		if code != 0 {
			return code
		}
		return results[0].Exit
	}
	failed := failedHosts(results)
	if len(failed) == 0 {
		if interrupted {
			fmt.Fprintln(stderr, "sx: interrupted")
			return 1
		}
		return code
	}
	if !o.asJSON && !o.ndjson && !o.diff && !o.mode.summary {
		fmt.Fprintf(stderr, "sx: %d of %d hosts failed: %s\n", len(failed), len(results), strings.Join(failed, ", "))
	}
	return 1
}

func failedHosts(results []runResult) []string {
	var failed []string
	for _, r := range results {
		switch {
		case r.TimedOut:
			failed = append(failed, r.Host+" (timed out)")
		case r.ErrorKind == errKindNotRun:
			failed = append(failed, r.Host+" (not run)")
		case r.Exit != 0:
			failed = append(failed, fmt.Sprintf("%s (exit %d)", r.Host, r.Exit))
		}
	}
	return failed
}
