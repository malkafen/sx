package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
)

const runUsage = `usage: sx run [-t tenant] [--json] [-T time] target [ssh-options] -- command
       sx run [-t tenant] [--json] [-T time] [-P n] -g groups -- command

Runs a command without the TUI on one host or, in parallel, on the hosts of
groups; group lines start with "host | ". Options of sx run go before the
target or --.

  -t, --tenant <t>     tenant (default: last used, else global)
  -g, --groups <g>     hosts in any of these groups, comma-separated
  -P, --parallel <n>   hosts at a time with -g (default 10)
  -T, --timeout <time> stop the command after this long on each host:
                       30 (seconds), 90s, 5m; exit 124
      --json           when all are done: [{host, exit, stdout, stderr,
                       duration_ms, timed_out, error}]

Examples:
  sx run web1 -- uptime
  sx run -g web,db -P 4 -- systemctl is-active nginx
  sx run -g prod --json -- df -h /
  sx run -T 30s web1 -- journalctl -f
  sx run -g prod -- 'lsblk --json'    --json for the remote command

Exit: the command's for one host, 124 timed out; with -g 0 if all exited 0,
else 1; 2 nothing ran; 64 usage error. Without a terminal ssh questions are refused
and the vault master password comes from SX_MASTER.
`

type runResult struct {
	Host       string `json:"host"`
	Exit       int    `json:"exit"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	DurationMs int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Error      string `json:"error,omitempty"`
}

// timeoutFlag is a duration given as seconds (30) or with a unit (90s, 5m).
type timeoutFlag time.Duration

func (f *timeoutFlag) String() string { return time.Duration(*f).String() }

func (f *timeoutFlag) Set(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		n, nerr := strconv.ParseUint(v, 10, 32)
		if nerr != nil {
			return err
		}
		d = time.Duration(n) * time.Second
	}
	if d <= 0 {
		return errors.New("must be positive")
	}
	*f = timeoutFlag(d)
	return nil
}

func runSub(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sx run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant, groups string
	var asJSON bool
	var timeout timeoutFlag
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
	for _, n := range []string{"T", "timeout"} {
		fs.Var(&timeout, n, "")
	}
	fs.BoolVar(&asJSON, "json", false, "")
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "sx run: %s\n%s", msg, synopsis(runUsage))
		return exitUsage
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, runUsage)
			return 0
		}
		return usageErr(flagMsg(err))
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
			return usageErr("-g goes without a target")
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
		if f := valueAfterTarget(rest[1:]); f != "" {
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
		return runCommand(t, rest[0], rest[1:], time.Duration(timeout), stdout, stderr)
	}
	jobs, code := runJobs(t, gs, rest, command, time.Duration(timeout), stderr)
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
		switch {
		case r.TimedOut:
			failed = append(failed, r.Host+" (timed out)")
		case r.Exit != 0:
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

var runLongFlags = []string{"json", "tenant", "groups", "parallel", "timeout"}

// runShortFlags are options of sx run that are also ssh options without a
// value; ssh would take their value as the remote command.
var runShortFlags = []string{"-T"}

// valueAfterTarget returns the first of runShortFlags among the ssh options
// args that is followed by a value instead of another option or --.
func valueAfterTarget(args []string) string {
	for i, a := range args {
		if a == "--" || i+1 == len(args) {
			break
		}
		if next := args[i+1]; slices.Contains(runShortFlags, a) && next != "--" && !strings.HasPrefix(next, "-") {
			return a
		}
	}
	return ""
}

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
func runJobs(t string, gs, rest, command []string, timeout time.Duration, stderr io.Writer) ([]runJob, int) {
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
		if j.s != nil {
			j.s.Timeout = timeout
		}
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
			if errors.Is(err, runner.ErrTimeout) {
				r.TimedOut, r.Error = true, fmt.Sprintf("timed out after %s", j.s.Timeout)
			} else if err != nil {
				r.Exit, r.Error = exitNotRun, err.Error()
			}
			if err != nil && !asJSON {
				fmt.Fprintf(errOut, "sx: %s\n", r.Error)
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
