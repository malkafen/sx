package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

type outputMode struct {
	onlyFailed, summary bool
	tail                int
}

type tailWriter struct {
	buf             bytes.Buffer
	limit, complete int
	cut             bool
}

func (w *tailWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.buf.Write(p)
	w.complete += bytes.Count(p, []byte{'\n'})
	keep := w.limit
	if p[len(p)-1] != '\n' {
		keep--
	}
	for w.complete > keep {
		w.buf.Next(bytes.IndexByte(w.buf.Bytes(), '\n') + 1)
		w.complete--
		w.cut = true
	}
	return len(p), nil
}

func writeSummary(w io.Writer, results []runResult, asJSON bool) error {
	failed, labels, notRun := []string{}, []string{}, []string{}
	for _, r := range results {
		if r.Exit == 0 {
			continue
		}
		label := r.Host
		if r.ErrorKind == errKindNotRun {
			notRun = append(notRun, r.Host)
			label += " (not run)"
		}
		failed, labels = append(failed, r.Host), append(labels, label)
	}
	n := len(results)
	if asJSON {
		return json.NewEncoder(w).Encode(struct {
			Total   int      `json:"total"`
			Success int      `json:"success"`
			Failed  int      `json:"failed"`
			Hosts   []string `json:"failed_hosts"`
			NotRun  []string `json:"not_run_hosts,omitempty"`
		}{n, n - len(failed), len(failed), failed, notRun})
	}
	names := ""
	if len(failed) > 0 {
		names = ": " + strings.Join(labels, ", ")
	}
	_, err := fmt.Fprintf(w, "%d total, %d succeeded, %d failed%s\n", n, n-len(failed), len(failed), names)
	return err
}

func writeCaptured(stdout, stderr io.Writer, r *runResult, reportCut bool) error {
	prefix := r.prefix
	write := func(w io.Writer, c *outputChunks) error {
		if c == nil {
			return nil
		}
		buf := bufio.NewWriter(w)
		w = buf
		var l *lineWriter
		if prefix != "" {
			l = &lineWriter{mu: new(sync.Mutex), w: w, pfx: prefix}
			w = l
		}
		for _, p := range c.parts {
			if _, err := w.Write(p); err != nil {
				return err
			}
		}
		if l != nil {
			l.flush()
		}
		return buf.Flush()
	}
	outErr := write(stdout, r.outData)
	if err := write(stderr, r.errData); err != nil {
		return cmp.Or(outErr, err)
	}
	if reportCut && r.Truncated {
		sep := ""
		if !endsWithNewline(r.errData, r.Stderr) {
			sep = "\n"
		}
		if _, err := fmt.Fprintf(stderr, "%s%ssx: output truncated\n", sep, prefix); err != nil {
			return cmp.Or(outErr, err)
		}
	}
	if r.Error != "" {
		_, err := fmt.Fprintf(stderr, "%ssx: %s\n", prefix, r.Error)
		return cmp.Or(outErr, err)
	}
	return outErr
}

func endsWithNewline(c *outputChunks, fallback string) bool {
	if c == nil {
		return strings.HasSuffix(fallback, "\n")
	}
	if len(c.parts) == 0 {
		return false
	}
	last := c.parts[len(c.parts)-1]
	if len(last) == 0 {
		return false
	}
	return last[len(last)-1] == '\n'
}
