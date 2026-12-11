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
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
)

const runUsage = `usage: sx run [-t tenant] [--json|--ndjson] [-T time] [-M size] target [ssh-options] -- command
       sx run [-t tenant] [--json|--ndjson] [-T time] [-M size] [-P n] -g groups -- command

Runs a command without the TUI on one host or, in parallel, on the hosts of
groups; group lines start with "host | ". Options of sx run go before the
target or --.

  -t, --tenant <t>     tenant (default: last used, else global)
  -g, --groups <g>     hosts in any of these groups, comma-separated
  -P, --parallel <n>   hosts at a time with -g (default 10)
  -T, --timeout <time> stop the command after this long on each host:
                       30 (seconds), 90s, 5m; exit 124
  -M, --max-output <size>
                       keep the first size bytes of stdout and of stderr
                       of each host, drop the rest: 65536, 64k, 1m
      --json           when all are done: [{host, exit, stdout, stderr,
                       duration_ms, timed_out, truncated, error}]
      --ndjson         one such object per line as each host is done

Examples:
  sx run web1 -- uptime
  sx run -g web,db -P 4 -- systemctl is-active nginx
  sx run -g prod --json -- df -h /
  sx run -T 30s web1 -- journalctl -f
  sx run -g web --json -M 64k -- cat /var/log/syslog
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
	Truncated  bool   `json:"truncated,omitempty"`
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

// sizeFlag is a number of bytes, with k or m for KiB or MiB.
type sizeFlag int64

func (f *sizeFlag) String() string { return sizeText(int64(*f)) }

func (f *sizeFlag) Set(v string) error {
	num, mult := strings.ToLower(v), int64(1)
	switch {
	case strings.HasSuffix(num, "k"):
		num, mult = num[:len(num)-1], 1<<10
	case strings.HasSuffix(num, "m"):
		num, mult = num[:len(num)-1], 1<<20
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n <= 0 || n > 1<<40/mult {
		return errors.New("bad size")
	}
	*f = sizeFlag(n * mult)
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// capWriter passes on the first left bytes, cut at a UTF-8 character, and
// drops the rest without an error, so the command is not stopped. The
// unfinished character at the end of a write waits for the next one or
// close, so a cut never splits it.
type capWriter struct {
	w    io.Writer
	left int64
	held []byte
	cut  bool
	last byte // the last byte passed on
}

func (c *capWriter) Write(p []byte) (int, error) {
	if c.cut {
		return len(p), nil
	}
	q := append(c.held, p...)
	c.held = nil
	if int64(len(q)) <= c.left {
		n := len(q) - partial(q)
		c.held = append([]byte(nil), q[n:]...)
		return len(p), c.pass(q[:n])
	}
	c.cut = true
	n := int(c.left)
	for n > 0 && !utf8.RuneStart(q[n]) {
		n--
	}
	return len(p), c.pass(q[:n])
}

func (c *capWriter) pass(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	c.left -= int64(len(b))
	c.last = b[len(b)-1]
	_, err := c.w.Write(b)
	return err
}

func (c *capWriter) close() {
	if !c.cut {
		_ = c.pass(c.held)
	}
	c.held = nil
}

// partial is the length of an unfinished UTF-8 character at the end of b.
func partial(b []byte) int {
	for i := len(b) - 1; i >= max(0, len(b)-utf8.UTFMax+1); i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return 0
			}
			return len(b) - i
		}
	}
	return 0
}

// capped wraps stdout and stderr in capWriters of limit bytes (none for 0).
// done passes on what they hold and tells what was cut, with a newline in
// front when stderr did not end with one.
func capped(limit int64, stdout, stderr io.Writer) (out, errOut io.Writer, done func() string) {
	if limit <= 0 {
		return stdout, stderr, func() string { return "" }
	}
	o, e := &capWriter{w: stdout, left: limit}, &capWriter{w: stderr, left: limit}
	return o, e, func() string {
		o.close()
		e.close()
		var which []string
		if o.cut {
			which = append(which, "stdout")
		}
		if e.cut {
			which = append(which, "stderr")
		}
		if len(which) == 0 {
			return ""
		}
		nl := ""
		if e.last != 0 && e.last != '\n' {
			nl = "\n"
		}
		return fmt.Sprintf("%ssx: %s cut at %s", nl, strings.Join(which, " and "), sizeText(limit))
	}
}

func runSub(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sx run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant, groups string
	var asJSON, ndjson bool
	var timeout timeoutFlag
	var maxOut sizeFlag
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
	for _, n := range []string{"M", "max-output"} {
		fs.Var(&maxOut, n, "")
	}
	fs.BoolVar(&asJSON, "json", false, "")
	fs.BoolVar(&ndjson, "ndjson", false, "")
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
	if asJSON && ndjson {
		return usageErr("--json or --ndjson, not both")
	}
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
	if f := runFlag(remote, []string{"json", "ndjson"}, false); f != "" {
		return usageErr(f + " goes before --")
	}
	t, code := commandTenant(tenant, stderr)
	if code != 0 {
		return code
	}
	if len(gs) == 0 && !asJSON && !ndjson {
		return runCommand(t, rest[0], rest[1:], time.Duration(timeout), int64(maxOut), stdout, stderr)
	}
	jobs, code := runJobs(t, gs, rest, command, time.Duration(timeout), stderr)
	if code != 0 {
		return code
	}
	var emit func(runResult)
	if ndjson {
		var mu sync.Mutex
		emit = func(r runResult) {
			b, _ := json.Marshal(r)
			mu.Lock()
			defer mu.Unlock()
			stdout.Write(append(b, '\n'))
		}
	}
	results := runAll(t, jobs, parallel, int64(maxOut), asJSON || ndjson, len(gs) > 0, emit, stdout, stderr)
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
	if !asJSON && !ndjson {
		fmt.Fprintf(stderr, "sx: %d of %d hosts failed: %s\n", len(failed), len(results), strings.Join(failed, ", "))
	}
	return 1
}

var runLongFlags = []string{"json", "ndjson", "tenant", "groups", "parallel", "timeout", "max-output"}

// runShortFlags are options of sx run that are also ssh options without a
// value; ssh would take their value as the remote command.
var runShortFlags = []string{"-T", "-M"}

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
// by line, with the host name in front for a group. emit, if set, gets each
// result as soon as it is final.
func runAll(t string, jobs []runJob, parallel int, maxOut int64, asJSON, prefix bool, emit func(runResult), stdout, stderr io.Writer) []runResult {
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
			if emit != nil {
				emit(*r)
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
			var po, pe *lineWriter
			switch {
			case asJSON:
				out, errOut = &ob, &eb
			case prefix:
				p := fmt.Sprintf("%-*s | ", width, j.host)
				po, pe = &lineWriter{mu: &mu, w: stdout, pfx: p}, &lineWriter{mu: &mu, w: stderr, pfx: p}
				out, errOut = po, pe
			default:
				out, errOut = stdout, stderr
			}
			cout, cerr, done := capped(maxOut, out, errOut)
			start := time.Now()
			code, err := j.s.Run(nil, cout, cerr, false)
			r.DurationMs = time.Since(start).Milliseconds()
			c := done()
			r.Exit, r.Stdout, r.Stderr = code, ob.String(), eb.String()
			if po != nil {
				po.flush()
				pe.flush()
			}
			if c != "" {
				r.Truncated = true
				if !asJSON {
					fmt.Fprintln(errOut, strings.TrimPrefix(c, "\n"))
				}
			}
			if errors.Is(err, runner.ErrTimeout) {
				r.TimedOut, r.Error = true, fmt.Sprintf("timed out after %s", j.s.Timeout)
			} else if err != nil {
				r.Exit, r.Error = exitNotRun, err.Error()
			}
			if err != nil && !asJSON {
				fmt.Fprintf(errOut, "sx: %s\n", r.Error)
			}
			if emit != nil {
				emit(*r)
			}
		}()
	}
	wg.Wait()
	return results
}

// lineWriter writes whole lines with a prefix; lines of several writers
// sharing mu do not mix.
type lineWriter struct {
	mu   *sync.Mutex
	w    io.Writer
	pfx  string
	buf  []byte
	file *os.File
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i+1]
		}
		if err := l.append(part); err != nil {
			l.discard()
			return 0, err
		}
		p = p[len(part):]
		if i >= 0 {
			if err := l.emit(); err != nil {
				l.discard()
				return 0, err
			}
		}
	}
	return n, nil
}

func (l *lineWriter) append(p []byte) error {
	if l.file == nil && len(l.buf)+len(p) <= 65536 {
		l.buf = append(l.buf, p...)
		return nil
	}
	if l.file == nil {
		f, err := os.CreateTemp("", "sx-line-*")
		if err != nil {
			return err
		}
		if err = os.Remove(f.Name()); err != nil {
			f.Close()
			return err
		}
		l.file = f
		if _, err = f.Write(l.buf); err != nil {
			return err
		}
		l.buf = nil
	}
	_, err := l.file.Write(p)
	return err
}

func (l *lineWriter) emit() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer l.discard()
	if _, err := io.WriteString(l.w, l.pfx); err != nil {
		return err
	}
	if l.file == nil {
		if _, err := l.w.Write(bytes.TrimRight(l.buf, "\r\n")); err != nil {
			return err
		}
	} else {
		end, err := l.file.Seek(0, io.SeekEnd)
		if err != nil {
			return err
		}
		var tail [4096]byte
		for end > 0 {
			n := int(min(end, int64(len(tail))))
			if _, err := l.file.ReadAt(tail[:n], end-int64(n)); err != nil {
				return err
			}
			trimmed := len(bytes.TrimRight(tail[:n], "\r\n"))
			end -= int64(n - trimmed)
			if trimmed > 0 {
				break
			}
		}
		if _, err := l.file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.CopyN(l.w, l.file, end); err != nil {
			return err
		}
	}
	_, err := io.WriteString(l.w, "\n")
	return err
}

func (l *lineWriter) discard() {
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
	l.buf = nil
}

func (l *lineWriter) flush() {
	if len(l.buf) > 0 || l.file != nil {
		_ = l.emit()
	}
}
