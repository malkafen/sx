package main

import (
	"encoding/json"
	"io"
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

func (c copyCommand) reportCopy(out io.Writer, code int) int {
	r := c.result
	if r.Stage == "" {
		r.Stage = "prepare"
	}
	r.Exit = code
	r.Status = "ok"
	if code != 0 {
		r.Status, r.ErrorKind = "failed", r.failure()
	} else if c.dryRun {
		r.Status = "planned"
	}
	report := copyReport{r.copyStatus, c.dryRun, []copyResult{}}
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
	case r.interrupted:
		return "interrupted"
	case r.Stage == "create":
		return "no_clobber"
	case r.Stage == "verify":
		return "verification_failed"
	case r.Stage == "transfer":
		return "transfer_failed"
	case r.Exit == exitUsage:
		return "usage"
	case r.Exit == exitDenied:
		return "policy_denied"
	}
	return "prepare_failed"
}
