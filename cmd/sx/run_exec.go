package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"sync"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
)

type runResult struct {
	Host             string `json:"host"`
	Exit             int    `json:"exit"`
	Stdout           string `json:"stdout"`
	Stderr           string `json:"stderr"`
	DurationMs       int64  `json:"duration_ms"`
	TimedOut         bool   `json:"timed_out,omitempty"`
	Truncated        bool   `json:"truncated,omitempty"`
	Error            string `json:"error,omitempty"`
	ErrorKind        string `json:"error_kind,omitempty"`
	Stage            string `json:"stage,omitempty"`
	SSHHint          string `json:"ssh_hint,omitempty"`
	prefix           string
	hosts            []string
	outHash, errHash [sha256.Size]byte
	outData          *outputChunks
	errData          *outputChunks
	writeErr         error
}

func (o *runOptions) runAll(ctx context.Context, jobs []app.Prepared, input []byte, stdin io.Reader, capture bool, emit func(*runResult), stdout, stderr io.Writer) []runResult {
	mode, diff, prefix := o.mode, o.diff, o.sel.Active()
	timeout, maxOut := time.Duration(o.timeout), int64(o.maxOut)
	results := make([]runResult, len(jobs))
	width := 0
	for _, j := range jobs {
		width = max(width, len(j.Host))
	}
	var mu sync.Mutex
	sem := make(chan struct{}, o.parallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		r := &results[i]
		r.Host = j.Host
		if prefix && (!capture || emit != nil) {
			r.prefix = fmt.Sprintf("%-*s | ", width, j.Host)
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			h := hostContext(ctx, timeout, stdout, stderr)
			defer h.stop()
			var out, errOut io.Writer
			var ob, eb outputChunks
			var po, pe *lineWriter
			ot, et := tailWriter{limit: mode.tail}, tailWriter{limit: mode.tail}
			switch {
			case mode.summary:
				out, errOut = io.Discard, io.Discard
			case mode.tail > 0:
				out, errOut = &ot, &et
			case capture:
				out, errOut = &ob, &eb
			case prefix:
				p := r.prefix
				po, pe = &lineWriter{mu: &mu, w: h.stdout, pfx: p}, &lineWriter{mu: &mu, w: h.stderr, pfx: p}
				out, errOut = po, pe
			default:
				out, errOut = h.streams(maxOut)
			}
			cout, cerr, done := capped(maxOut, out, errOut)
			var oh, eh hash.Hash
			if diff {
				oh, eh = sha256.New(), sha256.New()
				cout, cerr = io.MultiWriter(oh, cout), io.MultiWriter(eh, cerr)
			}
			var diagnostic bytes.Buffer
			if capture && !mode.summary {
				cerr = io.MultiWriter(&capWriter{w: &diagnostic, left: 4096}, cerr)
			}
			start := time.Now()
			in := stdin
			if input != nil {
				in = bytes.NewReader(input)
			}
			code, err := j.Session.Run(h.ctx, in, cout, cerr, false)
			r.DurationMs = time.Since(start).Milliseconds()
			c := done()
			if diff {
				oh.Sum(r.outHash[:0])
				eh.Sum(r.errHash[:0])
			}
			if mode.tail > 0 {
				ob.Write(ot.buf.Bytes())
				eb.Write(et.buf.Bytes())
				r.Truncated = ot.cut || et.cut
			}
			if capture && !mode.summary {
				r.outData, r.errData = &ob, &eb
			}
			if po != nil {
				po.flush()
				pe.flush()
			}
			if c != "" {
				r.Truncated = true
				if !capture {
					fmt.Fprintln(errOut, c)
				}
			}
			r.Exit, err = h.result(code, err)
			r.classify(code, err, timeout, &diagnostic)
			if err != nil && !capture {
				fmt.Fprintf(errOut, "sx: %s\n", r.Error)
			}
			if po != nil {
				r.writeErr = cmp.Or(po.err, pe.err)
				if r.Exit != 0 && errors.Is(r.writeErr, runner.ErrOutputInterrupted) {
					r.writeErr = nil
				}
			} else {
				r.writeErr = h.writeErr
			}
			if mode.onlyFailed && r.Exit == 0 {
				r.outData, r.errData = nil, nil
			} else if emit != nil {
				emit(r)
			}
		}()
	}
	wg.Wait()
	return results
}

func (r *runResult) classify(code int, err error, timeout time.Duration, diagnostic *bytes.Buffer) {
	if errors.Is(err, runner.ErrTimeout) {
		r.ErrorKind, r.Stage = "timeout", "run"
		r.TimedOut, r.Error = true, fmt.Sprintf("timed out after %s", timeout)
	} else if errors.Is(err, runner.ErrInterrupted) {
		r.ErrorKind, r.Stage, r.Error = "interrupted", "run", err.Error()
	} else if errors.Is(err, runner.ErrOutputInterrupted) {
		r.ErrorKind, r.Stage, r.Error = "output_interrupted", "run", err.Error()
	} else if err != nil {
		r.Exit, r.Error = exitNotRun, err.Error()
		r.ErrorKind, r.Stage = "local_error", "run"
		if errors.Is(err, runner.ErrNotRun) {
			r.ErrorKind = errKindNotRun
		}
	} else if code == 255 {
		r.ErrorKind, r.Stage = "ssh_or_remote_exit", "ssh"
		r.SSHHint = sshHint(diagnostic.String())
	} else if code != 0 {
		r.ErrorKind, r.Stage = "remote_exit", "run"
	}
}
