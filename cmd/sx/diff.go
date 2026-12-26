package main

import (
	"bufio"
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"
)

func groupDiffResults(results []runResult) []runResult {
	// Hash both complete byte streams before -M discards any output.
	type key struct {
		stdout, stderr      [sha256.Size]byte
		exit                int
		timedOut, truncated bool
		err, kind, stage    string
		hint                string
	}
	index := make(map[key]int)
	var groups []runResult
	for i := range results {
		r := &results[i]
		k := key{r.outHash, r.errHash, r.Exit, r.TimedOut, r.Truncated, r.Error, r.ErrorKind, r.Stage, r.SSHHint}
		j, ok := index[k]
		if !ok {
			j = len(groups)
			index[k] = j
			groups = append(groups, *r)
		}
		groups[j].hosts = append(groups[j].hosts, r.Host)
		r.outData, r.errData = nil, nil
	}
	slices.SortStableFunc(groups, func(a, b runResult) int { return cmp.Compare(len(b.hosts), len(a.hosts)) })
	return groups
}

func writeDiff(w, stderr io.Writer, results []runResult, asJSON bool) error {
	groups := groupDiffResults(results)
	if asJSON {
		return writeJSONResults(w, groups)
	}
	out := bufio.NewWriter(w)
	for _, r := range groups {
		noun := "hosts"
		if len(r.hosts) == 1 {
			noun = "host"
		}
		fmt.Fprintf(out, "%d %s [%s] exit=%d", len(r.hosts), noun, strings.Join(r.hosts, ", "), r.Exit)
		if r.Error != "" {
			fmt.Fprintf(out, " error=%s", r.Error)
		}
		if r.Truncated {
			fmt.Fprint(out, " truncated")
		}
		fmt.Fprintln(out)
		writeStream(out, "stdout", r.outData)
		writeStream(out, "stderr", r.errData)
	}
	if err := out.Flush(); err != nil {
		for _, r := range groups {
			writeStream(stderr, strings.Join(r.hosts, ", ")+" stderr", r.errData)
		}
		return err
	}
	return nil
}

func writeStream(w io.Writer, name string, c *outputChunks) {
	if c == nil || len(c.parts) == 0 {
		return
	}
	fmt.Fprintf(w, "  %s: ", name)
	for _, part := range c.parts {
		w.Write(part)
	}
	last := c.parts[len(c.parts)-1]
	if last[len(last)-1] != '\n' {
		fmt.Fprintln(w)
	}
}
