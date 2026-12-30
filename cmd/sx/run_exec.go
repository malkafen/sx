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

type runStreams struct {
	script         []byte
	stdin          io.Reader
	stdout, stderr io.Writer
}

func (s runStreams) input() io.Reader {
	if s.script != nil {
		return bytes.NewReader(s.script)
	}
	return s.stdin
}

func (o *runOptions) runAll(ctx context.Context, jobs []app.Prepared, streams runStreams, capture bool, emit func(*runResult)) []runResult {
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
			h := hostContext(ctx, timeout, streams.stdout, streams.stderr)
			defer h.stop()
			w := hostWriters{mode: mode, capture: capture, diff: diff, prefix: prefix}
			out, errOut := w.streams(h, &mu, r, maxOut)
			cout, cerr, done := capped(maxOut, out, errOut)
			cout, cerr = w.wrap(cout, cerr)
			start := time.Now()
			code, err := j.Session.Run(h.ctx, streams.input(), cout, cerr, false)
			r.DurationMs = time.Since(start).Milliseconds()
			w.finish(r, done(), errOut)
			r.Exit, err = h.result(code, err)
			r.classify(code, err, timeout, w.diagnostic)
			w.reportErrors(h, r, err, errOut)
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

type hostWriters struct {
	mode                  outputMode
	capture, diff, prefix bool
	ob, eb                *outputChunks
	ot, et                *tailWriter
	po, pe                *lineWriter
	oh, eh                hash.Hash
	diagnostic            *bytes.Buffer
}

func (w *hostWriters) streams(h *hostOutput, mu *sync.Mutex, r *runResult, maxOut int64) (out, errOut io.Writer) {
	w.ob, w.eb = new(outputChunks), new(outputChunks)
	w.ot, w.et = &tailWriter{limit: w.mode.tail}, &tailWriter{limit: w.mode.tail}
	switch {
	case w.mode.summary:
		out, errOut = io.Discard, io.Discard
	case w.mode.tail > 0:
		out, errOut = w.ot, w.et
	case w.capture:
		out, errOut = w.ob, w.eb
	case w.prefix:
		p := r.prefix
		w.po, w.pe = &lineWriter{mu: mu, w: h.stdout, pfx: p}, &lineWriter{mu: mu, w: h.stderr, pfx: p}
		out, errOut = w.po, w.pe
	default:
		out, errOut = h.streams(maxOut)
	}
	return out, errOut
}

func (w *hostWriters) wrap(cout, cerr io.Writer) (io.Writer, io.Writer) {
	if w.diff {
		w.oh, w.eh = sha256.New(), sha256.New()
		cout, cerr = io.MultiWriter(w.oh, cout), io.MultiWriter(w.eh, cerr)
	}
	w.diagnostic = new(bytes.Buffer)
	if w.capture && !w.mode.summary {
		cerr = io.MultiWriter(&capWriter{w: w.diagnostic, left: 4096}, cerr)
	}
	return cout, cerr
}

func (w *hostWriters) finish(r *runResult, cut string, errOut io.Writer) {
	if w.diff {
		w.oh.Sum(r.outHash[:0])
		w.eh.Sum(r.errHash[:0])
	}
	if w.mode.tail > 0 {
		w.ob.Write(w.ot.buf.Bytes())
		w.eb.Write(w.et.buf.Bytes())
		r.Truncated = w.ot.cut || w.et.cut
	}
	if w.capture && !w.mode.summary {
		r.outData, r.errData = w.ob, w.eb
	}
	if w.po != nil {
		w.po.flush()
		w.pe.flush()
	}
	if cut != "" {
		r.Truncated = true
		if !w.capture {
			fmt.Fprintln(errOut, cut)
		}
	}
}

func (w *hostWriters) reportErrors(h *hostOutput, r *runResult, err error, errOut io.Writer) {
	if err != nil && !w.capture {
		fmt.Fprintf(h.diagnostics(errOut), "sx: %s\n", r.Error)
	}
	if w.po != nil {
		r.writeErr = cmp.Or(w.po.err, w.pe.err)
		if r.Exit != 0 && errors.Is(r.writeErr, runner.ErrOutputInterrupted) {
			r.writeErr = nil
		}
	} else {
		r.writeErr = h.writeErr
	}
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
