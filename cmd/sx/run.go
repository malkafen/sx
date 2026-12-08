package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
)

const runUsage = `usage: sx run [-t tenant] [--json] target [ssh-options] -- command
       sx run [-t tenant] [--json] [-P n] -g groups -- command

Runs a command once without the TUI: on one host (as sx target -- command),
or on every host of the groups in parallel. Group output comes line by line
with the host name in front; --json prints, after all hosts are done, an
array of {host, exit, stdout, stderr, duration_ms, error}. Options of sx run
go before the target or -- : a --json after -- is an error (quote the
command to pass it on: -- 'lsblk --json').

Exit: the remote command's code for one host; for a group 0 when every host
exited 0, else 1; 2 when sx could not run anything, 64 for usage errors.
Without a terminal ssh questions are refused and the vault's master password
comes from SX_MASTER.

  -t, --tenant <t>     tenant (default: last used, else global)
  -g, --groups <g>     comma-separated groups: hosts in any of them
  -P, --parallel <n>   hosts at a time for -g (default 10)
      --json           JSON output for scripts and agents
  -h, --help           this help
`

type runResult struct {
	Host       string `json:"host"`
	Exit       int    `json:"exit"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

func runSub(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sx run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant, groups string
	var asJSON bool
	parallel := 10
	for _, n := range []string{"t", "tenant"} {
		fs.StringVar(&tenant, n, "", "")
	}
	for _, n := range []string{"g", "groups"} {
		fs.StringVar(&groups, n, "", "")
	}
	for _, n := range []string{"P", "parallel"} {
		fs.IntVar(&parallel, n, 10, "")
	}
	fs.BoolVar(&asJSON, "json", false, "")
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "sx run: %s\n\n%s", msg, runUsage)
		return exitUsage
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, runUsage)
			return 0
		}
		return usageErr(err.Error())
	}
	rest := fs.Args()
	if parallel < 1 {
		return usageErr("-P needs a number from 1")
	}
	gs, err := config.ParseGroups(groups)
	if err != nil {
		return usageErr(err.Error())
	}
	var command []string
	if len(gs) > 0 {
		if slices.Contains(rest[min(1, len(rest)):], "--") {
			return usageErr("-g runs on the hosts of the groups, not on a target")
		}
		command = rest
		if len(command) > 0 && command[0] == "--" {
			command = command[1:]
		}
	} else if len(rest) > 0 && hasCommand(rest[1:]) {
		command = rest[1:]
	}
	if len(command) == 0 {
		return usageErr("a command is needed after --")
	}
	remote := command
	if len(gs) == 0 {
		var opts []string
		opts, remote = runner.SplitSSHArgs(rest[1:])
		if f := runFlag(opts, runLongFlags, true); f != "" {
			return usageErr(f + " goes before the target")
		}
	}
	if f := runFlag(remote, []string{"json"}, false); f != "" {
		return usageErr(f + " goes before --")
	}
	t, code := commandTenant(tenant, stderr)
	if code != 0 {
		return code
	}
	if len(gs) == 0 && !asJSON {
		return runCommand(t, rest[0], rest[1:], stdout, stderr)
	}
	jobs, code := runJobs(t, gs, rest, command, stderr)
	if code != 0 {
		return code
	}
	results := runAll(t, jobs, parallel, asJSON, len(gs) > 0, stdout, stderr)
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(results); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return 1
		}
	}
	if len(gs) == 0 {
		return results[0].Exit
	}
	var failed []string
	for _, r := range results {
		if r.Exit != 0 {
			failed = append(failed, fmt.Sprintf("%s (exit %d)", r.Host, r.Exit))
		}
	}
	if len(failed) == 0 {
		return 0
	}
	if !asJSON {
		fmt.Fprintf(stderr, "sx: %d of %d hosts failed: %s\n", len(failed), len(results), strings.Join(failed, ", "))
	}
	return 1
}

var runLongFlags = []string{"json", "tenant", "groups", "parallel"}

// runFlag returns the first of args that sets one of the flags names of
// sx run: --name or --name=value, with single also -name.
func runFlag(args, names []string, single bool) string {
	for _, a := range args {
		name, ok := strings.CutPrefix(a, "--")
		if !ok && single {
			name, ok = strings.CutPrefix(a, "-")
		}
		name, _, _ = strings.Cut(name, "=")
		if ok && slices.Contains(names, name) {
			return a
		}
	}
	return ""
}

// commandTenant resolves the tenant of a command; it must exist (global is
// created when missing).
func commandTenant(flagT string, stderr io.Writer) (string, int) {
	t := config.CurrentTenant(flagT)
	if err := config.ValidateTenant(t); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return "", exitUsage
	}
	if err := config.EnsureTenant(t); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return "", exitNotRun
	}
	return t, 0
}

type runJob struct {
	host string
	s    *app.Session
	err  error
}

// runJobs prepares the sessions: the hosts of groups gs, else the target
// in rest[0] with its ssh options.
func runJobs(t string, gs, rest, command []string, stderr io.Writer) ([]runJob, int) {
	fail := func(err error) ([]runJob, int) {
		fmt.Fprintln(stderr, "sx:", err)
		return nil, exitNotRun
	}
	hosts, err := app.Hosts(t)
	if err != nil {
		return fail(err)
	}
	var jobs []runJob
	if len(gs) == 0 {
		q, names := app.ResolveTarget(rest[0], "", hosts)
		if len(names) > 1 {
			return fail(fmt.Errorf("%d hosts match %q: %s", len(names), rest[0], strings.Join(names, ", ")))
		}
		s, err := app.Prepare(app.Request{Tenant: t, Target: q, Args: rest[1:]})
		if err != nil {
			return fail(err)
		}
		jobs = []runJob{{host: s.Label(), s: s}}
	} else {
		if jobs = groupJobs(t, gs, hosts, command); len(jobs) == 0 {
			return fail(fmt.Errorf("no hosts in the groups %s of tenant %s", strings.Join(gs, ", "), t))
		}
	}
	var need []string
	for _, j := range jobs {
		if j.err == nil && j.s.NeedsVault() {
			need = append(need, j.s.PasswordHosts()...)
		}
	}
	if len(need) > 0 {
		slices.Sort(need)
		pw, err := vaultPasswords(t, slices.Compact(need), stdinTerminal())
		if err != nil {
			return fail(err)
		}
		for i, j := range jobs {
			if j.err == nil && j.s.NeedsVault() {
				jobs[i].err = j.s.UsePasswords(pw)
			}
		}
	}
	return jobs, 0
}

// groupJobs prepares the hosts in any of the groups gs, by name.
func groupJobs(t string, gs []string, hosts []app.HostView, command []string) []runJob {
	slices.SortStableFunc(hosts, func(a, b app.HostView) int { return strings.Compare(a.Name, b.Name) })
	args := append([]string{"--"}, command...)
	var jobs []runJob
	for _, h := range hosts {
		if !slices.ContainsFunc(h.Groups, func(g string) bool { return slices.Contains(gs, g) }) {
			continue
		}
		s, err := app.Prepare(app.Request{Tenant: t, Target: h.Name, Args: args})
		jobs = append(jobs, runJob{host: h.Name, s: s, err: err})
	}
	return jobs
}

func stdinTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// runAll runs the jobs, at most parallel at a time, without stdin and with
// ssh questions refused. Output is collected for JSON, else streamed line
// by line, with the host name in front for a group.
func runAll(t string, jobs []runJob, parallel int, asJSON, prefix bool, stdout, stderr io.Writer) []runResult {
	results := make([]runResult, len(jobs))
	width := 0
	for _, j := range jobs {
		width = max(width, len(j.host))
	}
	var mu sync.Mutex
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		r := &results[i]
		r.Host = j.host
		if j.err != nil {
			r.Exit, r.Error = exitNotRun, j.err.Error()
			if !asJSON {
				mu.Lock()
				fmt.Fprintf(stderr, "%-*s | sx: %v\n", width, j.host, j.err)
				mu.Unlock()
			}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var out, errOut io.Writer
			var ob, eb bytes.Buffer
			switch {
			case asJSON:
				out, errOut = &ob, &eb
			case prefix:
				p := fmt.Sprintf("%-*s | ", width, j.host)
				po, pe := &lineWriter{mu: &mu, w: stdout, pfx: p}, &lineWriter{mu: &mu, w: stderr, pfx: p}
				defer po.flush()
				defer pe.flush()
				out, errOut = po, pe
			default:
				out, errOut = stdout, stderr
			}
			start := time.Now()
			code, err := j.s.Run(nil, out, errOut, false)
			r.DurationMs = time.Since(start).Milliseconds()
			r.Exit, r.Stdout, r.Stderr = code, ob.String(), eb.String()
			if err != nil {
				r.Exit, r.Error = exitNotRun, err.Error()
				if !asJSON {
					fmt.Fprintf(errOut, "sx: %v\n", err)
				}
			}
		}()
	}
	wg.Wait()
	return results
}

// lineWriter writes whole lines with a prefix; lines of several writers
// sharing mu do not mix.
type lineWriter struct {
	mu  *sync.Mutex
	w   io.Writer
	pfx string
	buf []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		l.emit(l.buf[:i+1])
		l.buf = l.buf[i+1:]
	}
}

func (l *lineWriter) emit(line []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%s%s\n", l.pfx, bytes.TrimRight(line, "\r\n"))
}

func (l *lineWriter) flush() {
	if len(l.buf) > 0 {
		l.emit(append(l.buf, '\n'))
		l.buf = nil
	}
}
