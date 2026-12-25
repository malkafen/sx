package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"hash"
	"io"
	"os"
	"regexp"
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
	"github.com/malkafen/sx/internal/sshconfig"
)

const runUsage = `usage: sx run [--dry-run] [-t tenant] [--preset name] [--json|--ndjson] [-T time] [-M size] target [ssh-options] -- command
       sx run [--dry-run] [-t tenant] [--preset name] [--json|--ndjson] [-T time] [-M size] [--diff] [-P n] (-g groups | --regex pattern | --hosts names) [--and groups] [--exclude groups] -- command
       sx run [options] --script - (target | -g groups | --regex pattern | --hosts names)

Runs a command without the TUI on one host or, in parallel, on the hosts of
groups; group lines start with "host | ". Options of sx run go before the
target or --. After a target, ssh accepts -T and -M without values.
If ssh -G reports no positive ServerAliveInterval, sx sets it to 10 seconds.
A quiet command can run as long as the server replies.

      --only-failed    show only hosts with nonzero exit status
      --summary        show counts and failed host names only
      --tail <n>       keep the last n lines of each stream per host
      --script -       read up to 8 MiB from stdin and run sh -s on each host
      --diff           group matching results in text or JSON
      --dry-run        preview routes without ssh or vault access
      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>     tenant (default: last used, else global)
                       required outside the TUI if the last tenant is unavailable
  -g, --groups <g>     one comma-separated list, match any group
      --hosts <names>  exact saved names, comma-separated
      --and <groups>   require every listed group
      --exclude <groups> skip hosts in any listed group
      --regex <expr>   match full saved names (Go regexp, group mode)
  -P, --parallel <n>   hosts at a time in group mode (default 10)
  -T, --timeout <time> time per host including draining ssh output:
                       30 (seconds), 90s, 5m; exit 124; the remote command may continue
  -M, --max-output <size>
                       keep the first size bytes of stdout and of stderr
                       of each host, drop the rest: 65536, 64k, 1m
      --json           when all are done: [{host, exit, stdout, stderr,
                       duration_ms, timed_out, truncated, error,
                       error_kind, stage, ssh_hint}]
      --ndjson         one such object per line as each host is done

Examples:
  sx run web1 -- uptime
  sx run --dry-run web1 -J gate,inner -- uptime
  sx run -g web --json --script - < checks.sh
  sx run -g web,db -P 4 -- systemctl is-active nginx
  sx run -g prod --json -- df -h /
  sx run -T 30s web1 -- journalctl -f
  sx run -g web --json -M 64k -- cat /var/log/syslog
  sx run -g prod -- 'lsblk --json'    --json for the remote command

Exit: the command's for one host, 124 timed out; in group mode 0 if all exited 0,
else 1; 2 nothing ran; 3 denied by policy; 64 usage error.
A failed output write gives exit 1 even on timeout. A closed pipe, SIGINT,
SIGTERM or SIGHUP stops ssh and starts no further hosts. A group then exits 1.
Without a terminal on stdin, timeouts and signals stop local SSH jumps too.
JSON reports interrupted if a signal stops ssh and not_run for hosts
that never started, including during script input or vault unlock.
The remote command may still be running. Blocked output gets 2 more seconds.
If a signal cuts output after ssh succeeds, sx exits 1. Buffered results have no
host deadline. Without a terminal ssh questions are refused and the vault master
password comes from SX_MASTER.
`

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

// timeoutFlag is a duration given as seconds (30) or with a unit (90s, 5m).
type timeoutFlag time.Duration

func registerTimeout(fs *flag.FlagSet, timeout *timeoutFlag) {
	fs.Var(timeout, "T", "")
	fs.Var(timeout, "timeout", "")
}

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
	if c.cut && len(c.held) == 0 {
		return len(p), nil
	}
	q := p
	if len(c.held) > 0 {
		q = append(c.held, p...)
		c.held = nil
	}
	n := int(min(c.left, int64(len(q))))
	c.cut = n < len(q)
	if k := partial(q[:n]); k > 0 {
		// Bytes past the limit may complete a rune or reveal malformed input.
		tail := q[n-k:]
		if !utf8.FullRune(tail) {
			c.held = bytes.Clone(tail)
			n -= k
		} else if _, size := utf8.DecodeRune(tail); size > k {
			n -= k
		}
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
	_ = c.pass(c.held[:min(c.left, int64(len(c.held)))])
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

type runOptions struct {
	preset, tenant               string
	sel                          app.Selection
	script                       bool
	mode                         outputMode
	asJSON, ndjson, dryRun, diff bool
	timeout                      timeoutFlag
	maxOut                       sizeFlag
	parallel                     int
	groupLists                   []string
	dryRunFlags                  int
	conflictingDryRun            bool

	compact       bool
	rest, command []string
}

func runSub(args []string, stdout, stderr io.Writer) int {
	ctx, stdout, stderr, stop := runContext(stdout, stderr)
	defer stop()
	var o runOptions
	fs := o.flags()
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
	o.rest = fs.Args()
	if msg := o.validate(args); msg != "" {
		return usageErr(msg)
	}
	if !o.sel.Active() && len(o.rest) > 0 {
		var misplaced string
		o.command, _, misplaced = targetCommand(o.rest[1:])
		if misplaced != "" {
			fmt.Fprintf(stderr, "sx run: %s goes before the target\n", misplaced)
			return exitUsage
		}
	}
	if msg := o.commandError(); msg != "" {
		return usageErr(msg)
	}
	diag := runDiagnostics{stderr, o.asJSON || o.ndjson}
	opts := tenantOptions{createGlobal: !o.dryRun && !o.script, syncMissing: !o.dryRun}
	t, code := commandTenant(o.tenant, opts, diag)
	if code != 0 {
		return code
	}
	if o.dryRun {
		return previewRun(t, o.preset, o.sel, o.rest, o.command, o.script, o.asJSON, o.ndjson, stdout, stderr)
	}
	var input []byte
	if o.script && ctx.Err() == nil {
		if stdinTerminal() {
			return usageErr("--script - needs redirected stdin")
		}
		var err error
		input, err = readScript(ctx, os.Stdin)
		if err != nil {
			return diag.fail("script_error", err)
		}
		if input != nil && t == config.DefaultTenant {
			if err := config.EnsureTenant(t); err != nil {
				return diag.fail("tenant_error", err)
			}
		}
	}
	var stdin io.Reader
	if !o.sel.Active() && !o.script && !stdinTerminal() {
		stdin = os.Stdin
	}
	_ = sshconfig.Sync()
	if !o.sel.Active() && !o.asJSON && !o.ndjson && !o.script && !o.compact {
		return runCommand(ctx, t, o.preset, o.rest[0], o.rest[1:], time.Duration(o.timeout), int64(o.maxOut), stdout, stderr)
	}
	plan, code := runJobs(ctx, t, o.preset, o.sel, o.rest, o.command, o.script, diag)
	if code != 0 {
		return code
	}
	if ctx.Err() == nil && plan.snapshot != nil {
		remove, err := plan.snapshot()
		if err != nil {
			return diag.fail("prepare_failed", err)
		}
		defer remove()
	}
	for _, j := range plan.jobs {
		if ctx.Err() != nil {
			break
		}
		if j.Session.NeedsVault() {
			if err := j.Session.UsePasswordsContext(ctx, plan.passwords); err != nil && ctx.Err() == nil {
				return diag.fail("prepare_failed", fmt.Errorf("%s: %w", j.Host, err))
			}
		}
	}
	return o.runPrepared(ctx, plan.jobs, input, stdin, stdout, stderr)
}

// A redirected stdin can block until the process exits. On cancellation
// resolve the targets without a script so each gets its normal not_run result.
func readScript(ctx context.Context, stdin io.Reader) ([]byte, error) {
	const limit = 8 << 20
	var input []byte
	var err error
	done := make(chan struct{})
	go func() {
		input, err = io.ReadAll(io.LimitReader(stdin, limit+1))
		close(done)
	}()
	select {
	case <-ctx.Done():
		return nil, nil
	case <-done:
		if err != nil {
			return nil, fmt.Errorf("read script: %w", err)
		}
		if len(input) == 0 || len(input) > limit {
			return nil, errors.New("script must be 1 byte to 8 MiB")
		}
		return input, nil
	}
}

func (o *runOptions) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("sx run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPreset(fs, &o.preset)
	o.registerSelectionFlags(fs)
	fs.Func("script", "", func(v string) error {
		if v != "-" || o.script {
			return errors.New("expected -")
		}
		o.script = true
		return nil
	})
	fs.BoolVar(&o.mode.onlyFailed, "only-failed", false, "")
	fs.BoolVar(&o.mode.summary, "summary", false, "")
	fs.Func("tail", "", func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return errors.New("expected a positive number")
		}
		o.mode.tail = n
		return nil
	})
	o.parallel = 10
	registerTenant(fs, &o.tenant)
	for _, n := range []string{"g", "groups"} {
		fs.Func(n, "", func(v string) error {
			o.groupLists = append(o.groupLists, v)
			return nil
		})
	}
	for _, n := range []string{"P", "parallel"} {
		fs.IntVar(&o.parallel, n, 10, "")
	}
	registerTimeout(fs, &o.timeout)
	for _, n := range []string{"M", "max-output"} {
		fs.Var(&o.maxOut, n, "")
	}
	fs.BoolVar(&o.diff, "diff", false, "")
	fs.BoolFunc("dry-run", "", func(v string) error {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		if o.dryRunFlags > 0 && o.dryRun != enabled {
			o.conflictingDryRun = true
		}
		o.dryRunFlags++
		o.dryRun = enabled
		return nil
	})
	fs.BoolVar(&o.asJSON, "json", false, "")
	fs.BoolVar(&o.ndjson, "ndjson", false, "")
	return fs
}

func (o *runOptions) registerSelectionFlags(fs *flag.FlagSet) {
	fs.Func("hosts", "", func(v string) error {
		for _, part := range strings.Split(v, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				return errors.New("empty host")
			}
			o.sel.Hosts = append(o.sel.Hosts, name)
		}
		return nil
	})
	for name, dst := range map[string]*[]string{"and": &o.sel.Require, "exclude": &o.sel.Exclude} {
		fs.Func(name, "", func(v string) error {
			gs, err := config.ParseGroups(v)
			if err != nil {
				return err
			}
			if len(gs) == 0 {
				return errors.New("empty group list")
			}
			*dst = append(*dst, gs...)
			return nil
		})
	}
	fs.Func("regex", "", func(v string) error {
		if v == "" || o.sel.Pattern != nil {
			return errors.New("expected one nonempty pattern")
		}
		re, err := regexp.Compile(v)
		if err != nil {
			return err
		}
		re.Longest()
		o.sel.Pattern = re
		return nil
	})
}

func (o *runOptions) validate(args []string) string {
	if o.conflictingDryRun {
		return "conflicting --dry-run values"
	}
	for i := range len(args) - 1 {
		if args[i] == "--exclude" && args[i+1] == "--" {
			return "use --exclude=-- for a literal group"
		}
	}
	// flag can consume a standalone --dry-run as another option's value.
	// Only inspect the parsed prefix, leaving SSH and remote arguments alone.
	for _, arg := range args[:len(args)-len(o.rest)] {
		name, _, _ := strings.Cut(arg, "=")
		if name == "--dry-run" || name == "-dry-run" {
			o.dryRunFlags--
		}
	}
	if o.dryRunFlags != 0 {
		return "use option=--dry-run for a literal value"
	}
	// flag takes the -- that ends its arguments out of rest, so rest is a
	// tail of args and the token before it is that --; a -- left in rest was
	// written after a target or inside the command.
	sep := len(o.rest) < len(args) && args[len(args)-len(o.rest)-1] == "--"
	if o.asJSON && o.ndjson {
		return "--json or --ndjson, not both"
	}
	if o.mode.summary && (o.ndjson || o.diff || o.mode.onlyFailed || o.mode.tail > 0 || o.maxOut > 0) {
		return "--summary conflicts with output filters, --diff and --ndjson"
	}
	if o.mode.tail > 0 && o.maxOut > 0 {
		return "choose --tail or -M"
	}
	o.compact = o.mode != (outputMode{})
	if o.compact && o.dryRun {
		return "--dry-run has no results to filter"
	}
	if o.parallel < 1 {
		return "-P needs a number from 1"
	}
	for _, list := range o.groupLists {
		gs, err := config.ParseGroups(list)
		if err != nil {
			return err.Error()
		}
		if len(gs) == 0 {
			return "-g needs a group name"
		}
		o.sel.Groups = gs
	}
	if len(o.groupLists) > 1 {
		return "repeated -g: use one comma-separated list"
	}
	if len(o.sel.Hosts) > 0 && (len(o.sel.Groups) > 0 || o.sel.Pattern != nil) {
		return "choose --hosts, -g or --regex"
	}
	if o.sel.Pattern != nil && len(o.sel.Groups) > 0 {
		return "choose -g or --regex"
	}
	filtered := len(o.sel.Require)+len(o.sel.Exclude) > 0
	if filtered && !o.sel.Active() {
		return "--and and --exclude need -g, --hosts or --regex"
	}
	return o.validateSelection(sep, filtered)
}

func (o *runOptions) validateSelection(sep, filtered bool) string {
	if o.script {
		selection := o.sel.Active()
		if selection && (sep || len(o.rest) != 0) || !selection && len(o.rest) != 1 {
			return "--script - needs one target or selection and no command"
		}
		if selection {
			o.rest, sep = []string{"sh", "-s"}, true
		} else {
			o.rest = append(o.rest, "--", "sh", "-s")
		}
	}
	if (filtered || len(o.sel.Hosts) > 0 || o.sel.Pattern != nil) && !sep {
		return "selection needs -- before the command"
	}
	if o.diff && !o.sel.Active() {
		return "--diff needs -g, --hosts or --regex"
	}
	if o.diff && (o.dryRun || o.ndjson) {
		return "--diff conflicts with --dry-run and --ndjson"
	}
	if o.sel.Active() {
		if !sep && slices.Contains(o.rest, "--") {
			return "-g goes without a target"
		}
		o.command = o.rest
	}
	return ""
}

func (o *runOptions) commandError() string {
	remote := o.command
	// A second -- alone is still a missing command, but belongs to ssh otherwise.
	if o.sel.Active() && len(remote) > 0 && remote[0] == "--" {
		remote = remote[1:]
	}
	if len(remote) == 0 {
		return "a command is needed after --"
	}
	if blankCommand(remote) {
		return "the command is empty"
	}
	for _, a := range remote {
		name, _, _ := strings.Cut(a, "=")
		switch name {
		case "--json", "--ndjson", "--dry-run":
			return a + " goes before --"
		}
	}
	return ""
}

func (o *runOptions) runPrepared(ctx context.Context, jobs []app.Prepared, input []byte, stdin io.Reader, stdout, stderr io.Writer) int {
	var emit func(*runResult)
	var emitErr error
	capture := o.asJSON || o.ndjson || o.diff || o.compact
	if o.ndjson || (o.compact && !o.asJSON && !o.diff && !o.mode.summary) {
		var mu sync.Mutex
		emit = func(r *runResult) {
			mu.Lock()
			defer mu.Unlock()
			if emitErr == nil && !o.ndjson {
				emitErr = writeCaptured(stdout, stderr, r, o.mode.tail == 0)
			} else if emitErr == nil {
				emitErr = writeJSONResult(stdout, r, false)
				if emitErr == nil {
					_, emitErr = io.WriteString(stdout, "\n")
				}
			}
			r.outData, r.errData = nil, nil
		}
	}
	results := o.runAll(ctx, jobs, input, stdin, capture, emit, stdout, stderr)
	shown := results
	if o.mode.onlyFailed && (o.asJSON || o.diff) {
		shown = slices.DeleteFunc(slices.Clone(results), func(r runResult) bool { return r.Exit == 0 })
	}
	if o.mode.summary {
		emitErr = writeSummary(stdout, results, o.asJSON)
	} else if o.diff {
		emitErr = writeDiff(stdout, shown, o.asJSON)
	} else if o.asJSON {
		emitErr = writeJSONResults(stdout, shown)
	}
	pipeErr := closedPipe(ctx)
	interrupted := ctx.Err() != nil && pipeErr == nil
	for _, r := range results {
		if p, ok := stderr.(*pipeWriter); ok && r.TimedOut && !capture {
			// A full stderr must not restart the wait for the failure summary.
			p.stopWaiting()
		}
		if emitErr == nil {
			emitErr = r.writeErr
		}
	}
	emitErr = cmp.Or(emitErr, pipeErr)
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

var runLongFlags = []string{"only-failed", "summary", "tail", "script", "diff", "dry-run", "json", "ndjson", "tenant", "preset", "groups", "regex", "hosts", "and", "exclude", "parallel", "timeout", "max-output"}

type tenantOptions struct {
	createGlobal bool
	syncMissing  bool
}

func commandTenant(flagT string, opts tenantOptions, diag runDiagnostics) (string, int) {
	t, warning := config.RecordedTenant()
	if flagT != "" {
		if err := config.ValidateTenant(flagT); err != nil {
			fmt.Fprintln(diag, "sx:", err)
			return "", exitUsage
		}
		t = flagT
	} else if t == "" {
		return "", diag.fail("tenant_error", fmt.Errorf("%w, use -t", warning))
	}
	var err error
	if t != config.DefaultTenant || opts.createGlobal {
		err = config.EnsureTenant(t)
	}
	if warning != nil && (flagT != "" || err == nil) {
		fmt.Fprintln(diag, "sx:", warning)
	}
	if err != nil {
		if opts.syncMissing && errors.Is(err, config.ErrNotFound) {
			_ = sshconfig.SyncWithout(t)
		}
		if flagT == "" {
			err = fmt.Errorf("%w, use -t", err)
		}
		return "", diag.fail("tenant_error", err)
	}
	return t, 0
}

type runPlan struct {
	jobs      []app.Prepared
	passwords map[string]string
	snapshot  func() (func(), error)
}

// runJobs prepares the sessions: the selected hosts, else the target
// in rest[0] with its ssh options, and checks the policy for all of them. A
// script runs without a pty.
func runJobs(ctx context.Context, t, preset string, sel app.Selection, rest, command []string, script bool, diag runDiagnostics) (*runPlan, int) {
	fail := func(err error) (*runPlan, int) {
		return nil, diag.fail("prepare_failed", err)
	}
	plan := &runPlan{}
	if !sel.Active() {
		s, err := app.Prepare(commandRequest(t, preset, rest[0], rest[1:]))
		if err != nil {
			return fail(err)
		}
		plan.jobs = []app.Prepared{{Host: s.Label(), Session: s}}
	} else {
		var err error
		plan.jobs, plan.snapshot, err = app.PrepareGroup(t, preset, sel, command)
		if err != nil {
			return fail(err)
		}
	}
	var need []string
	sessions := make([]*app.Session, 0, len(plan.jobs))
	for _, j := range plan.jobs {
		if j.Err != nil {
			return fail(fmt.Errorf("%s: %w", j.Host, j.Err))
		}
		if j.Session != nil {
			j.Session.NoTTY = script
		}
		sessions = append(sessions, j.Session)
		if j.Session.NeedsVault() {
			need = append(need, j.Session.PasswordHosts()...)
		}
	}
	if err := app.CheckRun(sessions, script); err != nil {
		return fail(err)
	}
	if len(need) > 0 && ctx.Err() == nil {
		slices.Sort(need)
		interactive := stdinTerminal()
		pw, err := vaultPasswords(ctx, t, slices.Compact(need), interactive)
		if err != nil && ctx.Err() == nil {
			if masterEnv == "" && !interactive {
				return nil, diag.fail("vault_locked", err)
			}
			return nil, diag.fail("vault_error", err)
		}
		plan.passwords = pw
	}
	return plan, 0
}

func stdinTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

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
					fmt.Fprintln(errOut, strings.TrimPrefix(c, "\n"))
				}
			}
			r.Exit, err = h.result(code, err)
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

// lineWriter writes whole lines with a prefix; lines of several writers
// sharing mu do not mix. Write never fails, since an error would stop the
// remote command; err keeps the first one.
type lineWriter struct {
	mu    *sync.Mutex
	w     io.Writer
	pfx   string
	buf   []byte
	split bool
	err   error
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	if l.buf == nil {
		l.buf = make([]byte, 0, 65536)
	}
	for len(p) > 0 {
		space := 65536 - len(l.buf)
		if i := bytes.IndexByte(p[:min(len(p), space+1)], '\n'); i >= 0 {
			l.buf = append(l.buf, p[:i]...)
			line := bytes.TrimSuffix(l.buf, []byte{'\r'})
			if !l.split || len(line) > 0 {
				l.emitChunk(line)
			}
			l.buf = l.buf[:0]
			l.split = false
			p = p[i+1:]
			continue
		}
		part := p[:min(len(p), space)]
		l.buf = append(l.buf, part...)
		p = p[len(part):]
		if len(l.buf) == 65536 {
			// A trailing CR may be half of a CRLF split across writes.
			if len(p) == 0 && l.buf[len(l.buf)-1] == '\r' {
				break
			}
			end := len(l.buf) - partial(l.buf)
			l.emitChunk(l.buf[:end])
			copy(l.buf, l.buf[end:])
			l.buf = l.buf[:len(l.buf)-end]
			l.split = true
		}
	}
	return n, nil
}

func (l *lineWriter) emitChunk(line []byte) {
	if _, ok := l.w.(*pipeWriter); !ok {
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	_, err := fmt.Fprintf(l.w, "%s%s\n", l.pfx, line)
	l.err = cmp.Or(l.err, err)
}

func (l *lineWriter) flush() {
	if len(l.buf) > 0 {
		l.emitChunk(l.buf)
		l.buf = nil
	}
}
