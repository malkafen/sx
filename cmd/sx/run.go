package main

import (
	"bytes"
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
target or --.

      --only-failed    show only hosts with nonzero exit status
      --summary        show counts and failed host names only
      --tail <n>       keep the last n lines of each stream per host
      --script -       read up to 8 MiB from stdin and run sh -s on each host
      --diff           group matching results in text or JSON
      --dry-run        preview routes without ssh or vault access
      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>     tenant (default: last used, else global)
  -g, --groups <g>     one comma-separated list, match any group
      --hosts <names>  exact saved names, comma-separated
      --and <groups>   require every listed group
      --exclude <groups> skip hosts in any listed group
      --regex <expr>   match full saved names (Go regexp, group mode)
  -P, --parallel <n>   hosts at a time in group mode (default 10)
  -T, --timeout <time> stop ssh after this long on each host:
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
  sx run -g web --json --script - < checks.sh
  sx run -g web,db -P 4 -- systemctl is-active nginx
  sx run -g prod --json -- df -h /
  sx run -T 30s web1 -- journalctl -f
  sx run -g web --json -M 64k -- cat /var/log/syslog
  sx run -g prod -- 'lsblk --json'    --json for the remote command

Exit: the command's for one host, 124 timed out; in group mode 0 if all exited 0,
else 1; 2 nothing ran; 64 usage error. Without a terminal ssh questions are refused
and the vault master password comes from SX_MASTER.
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
	var preset string
	registerPreset(fs, &preset)
	var tenant string
	var sel app.Selection
	fs.Func("hosts", "", func(v string) error {
		for _, part := range strings.Split(v, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				return errors.New("empty host")
			}
			sel.Hosts = append(sel.Hosts, name)
		}
		return nil
	})
	for name, dst := range map[string]*[]string{"and": &sel.Require, "exclude": &sel.Exclude} {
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
		if v == "" || sel.Pattern != nil {
			return errors.New("expected one nonempty pattern")
		}
		re, err := regexp.Compile(v)
		if err != nil {
			return err
		}
		re.Longest()
		sel.Pattern = re
		return nil
	})
	var script bool
	fs.Func("script", "", func(v string) error {
		if v != "-" || script {
			return errors.New("expected -")
		}
		script = true
		return nil
	})
	var mode outputMode
	fs.BoolVar(&mode.onlyFailed, "only-failed", false, "")
	fs.BoolVar(&mode.summary, "summary", false, "")
	fs.Func("tail", "", func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return errors.New("expected a positive number")
		}
		mode.tail = n
		return nil
	})
	var asJSON, ndjson, dryRun, diff bool
	var timeout timeoutFlag
	var maxOut sizeFlag
	parallel := 10
	registerTenant(fs, &tenant)
	var groupLists []string
	for _, n := range []string{"g", "groups"} {
		fs.Func(n, "", func(v string) error {
			groupLists = append(groupLists, v)
			return nil
		})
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
	fs.BoolVar(&diff, "diff", false, "")
	var dryRunFlags int
	var conflictingDryRun bool
	fs.BoolFunc("dry-run", "", func(v string) error {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return err
		}
		if dryRunFlags > 0 && dryRun != enabled {
			conflictingDryRun = true
		}
		dryRunFlags++
		dryRun = enabled
		return nil
	})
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
	if conflictingDryRun {
		return usageErr("conflicting --dry-run values")
	}
	// flag can consume a standalone --dry-run as another option's value.
	// Only inspect the parsed prefix, leaving SSH and remote arguments alone.
	for _, arg := range args[:len(args)-len(rest)] {
		name, _, _ := strings.Cut(arg, "=")
		if name == "--dry-run" || name == "-dry-run" {
			dryRunFlags--
		}
	}
	if dryRunFlags != 0 {
		return usageErr("use option=--dry-run for a literal value")
	}
	// flag takes the -- that ends its arguments out of rest, so rest is a
	// tail of args and the token before it is that --; a -- left in rest was
	// written after a target or inside the command.
	sep := len(rest) < len(args) && args[len(args)-len(rest)-1] == "--"
	if asJSON && ndjson {
		return usageErr("--json or --ndjson, not both")
	}
	if mode.summary && (ndjson || diff || mode.onlyFailed || mode.tail > 0 || maxOut > 0) {
		return usageErr("--summary conflicts with output filters, --diff and --ndjson")
	}
	if mode.tail > 0 && maxOut > 0 {
		return usageErr("choose --tail or -M")
	}
	compact := mode != (outputMode{})
	if compact && dryRun {
		return usageErr("--dry-run has no results to filter")
	}
	if parallel < 1 {
		return usageErr("-P needs a number from 1")
	}
	for _, list := range groupLists {
		gs, err := config.ParseGroups(list)
		if err != nil {
			return usageErr(err.Error())
		}
		if len(gs) == 0 {
			return usageErr("-g needs a group name")
		}
		sel.Groups = gs
	}
	if len(groupLists) > 1 {
		return usageErr("repeated -g: use one comma-separated list")
	}
	if len(sel.Hosts) > 0 && (len(sel.Groups) > 0 || sel.Pattern != nil) {
		return usageErr("choose --hosts, -g or --regex")
	}
	if sel.Pattern != nil && len(sel.Groups) > 0 {
		return usageErr("choose -g or --regex")
	}
	filtered := len(sel.Require)+len(sel.Exclude) > 0
	if filtered && !sel.Active() {
		return usageErr("--and and --exclude need -g, --hosts or --regex")
	}
	if script {
		if sep || sel.Active() && len(rest) != 0 || !sel.Active() && len(rest) != 1 {
			return usageErr("--script - needs one target or selection and no command")
		}
		if sel.Active() {
			rest, sep = []string{"sh", "-s"}, true
		} else {
			rest = append(rest, "--", "sh", "-s")
		}
	}
	if (filtered || len(sel.Hosts) > 0 || sel.Pattern != nil) && !sep {
		return usageErr("selection needs -- before the command")
	}
	if diff && !sel.Active() {
		return usageErr("--diff needs -g, --hosts or --regex")
	}
	if diff && (dryRun || ndjson) {
		return usageErr("--diff conflicts with --dry-run and --ndjson")
	}
	var command []string
	if sel.Active() {
		if !sep && slices.Contains(rest, "--") {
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
	if !sel.Active() {
		var opts []string
		opts, remote = runner.SplitSSHArgs(rest[1:])
		if f := runFlag(opts, runLongFlags, true); f != "" {
			return usageErr(f + " goes before the target")
		}
		if f := valueAfterTarget(rest[1:]); f != "" {
			return usageErr(f + " goes before the target")
		}
	}
	if blankCommand(remote) {
		return usageErr("the command is empty")
	}
	if f := runFlag(remote, []string{"json", "ndjson", "dry-run"}, false); f != "" {
		return usageErr(f + " goes before --")
	}
	if dryRun {
		return previewRun(tenant, preset, sel, rest, asJSON, ndjson, stdout, stderr)
	}
	diag := runDiagnostics{stderr, asJSON || ndjson}
	var input []byte
	if script {
		if stdinTerminal() {
			return usageErr("--script - needs redirected stdin")
		}
		const limit = 8 << 20
		var err error
		input, err = io.ReadAll(io.LimitReader(os.Stdin, limit+1))
		if err != nil {
			return diag.fail("script_error", fmt.Errorf("read script: %w", err))
		}
		if len(input) == 0 || len(input) > limit {
			return diag.fail("script_error", errors.New("script must be 1 byte to 8 MiB"))
		}
	}
	var stdin io.Reader
	if !sel.Active() && !script && !stdinTerminal() {
		stdin = os.Stdin
	}
	_ = sshconfig.Sync()
	t, code := commandTenant(tenant, diag)
	if code != 0 {
		return code
	}
	if !sel.Active() && !asJSON && !ndjson && !script && !compact {
		return runCommand(t, preset, rest[0], rest[1:], time.Duration(timeout), int64(maxOut), stdout, stderr)
	}
	jobs, code := runJobs(t, preset, sel, rest, command, time.Duration(timeout), script, diag)
	if code != 0 {
		return code
	}
	var emit func(*runResult)
	var emitErr error
	capture := asJSON || ndjson || diff || compact
	if ndjson || (compact && !asJSON && !diff && !mode.summary) {
		var mu sync.Mutex
		emit = func(r *runResult) {
			mu.Lock()
			defer mu.Unlock()
			if emitErr == nil && !ndjson {
				emitErr = writeCaptured(stdout, stderr, r, mode.tail == 0)
			} else if emitErr == nil {
				emitErr = writeJSONResult(stdout, r, false)
				if emitErr == nil {
					_, emitErr = io.WriteString(stdout, "\n")
				}
			}
			r.outData, r.errData = nil, nil
		}
	}
	results := runAll(jobs, input, stdin, parallel, int64(maxOut), mode, capture, diff, sel.Active(), emit, stdout, stderr)
	shown := results
	if mode.onlyFailed && (asJSON || diff) {
		shown = slices.DeleteFunc(slices.Clone(results), func(r runResult) bool { return r.Exit == 0 })
	}
	if mode.summary {
		emitErr = writeSummary(stdout, results, asJSON)
	} else if diff {
		emitErr = writeDiff(stdout, shown, asJSON)
	} else if asJSON {
		emitErr = writeJSONResults(stdout, shown)
	}
	if emitErr != nil {
		fmt.Fprintln(stderr, "sx:", emitErr)
		return 1
	}
	if !sel.Active() {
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
	if !asJSON && !ndjson && !diff && !mode.summary {
		fmt.Fprintf(stderr, "sx: %d of %d hosts failed: %s\n", len(failed), len(results), strings.Join(failed, ", "))
	}
	return 1
}

var runLongFlags = []string{"only-failed", "summary", "tail", "script", "diff", "dry-run", "json", "ndjson", "tenant", "preset", "groups", "regex", "hosts", "and", "exclude", "parallel", "timeout", "max-output"}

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
func commandTenant(flagT string, diag runDiagnostics) (string, int) {
	warnGlobalConfig(diag)
	t := config.CurrentTenant(flagT)
	if err := config.ValidateTenant(t); err != nil {
		fmt.Fprintln(diag, "sx:", err)
		return "", exitUsage
	}
	if err := config.EnsureTenant(t); err != nil {
		return "", diag.fail("tenant_error", err)
	}
	return t, 0
}

// runJobs prepares the sessions: the selected hosts, else the target
// in rest[0] with its ssh options. noTTY keeps ssh from allocating a pty.
func runJobs(t, preset string, sel app.Selection, rest, command []string, timeout time.Duration, noTTY bool, diag runDiagnostics) ([]app.Prepared, int) {
	fail := func(err error) ([]app.Prepared, int) {
		return nil, diag.fail("prepare_failed", err)
	}
	var jobs []app.Prepared
	if !sel.Active() {
		s, err := app.Prepare(commandRequest(t, preset, rest[0], rest[1:]))
		if err != nil {
			return fail(err)
		}
		jobs = []app.Prepared{{Host: s.Label(), Session: s}}
	} else {
		var err error
		jobs, err = app.PrepareGroup(t, preset, sel, command)
		if err != nil {
			return fail(err)
		}
	}
	var need []string
	for _, j := range jobs {
		if j.Err != nil {
			return fail(fmt.Errorf("%s: %w", j.Host, j.Err))
		}
		if j.Session != nil {
			j.Session.Timeout, j.Session.NoTTY = timeout, noTTY
		}
		if j.Session.NeedsVault() {
			need = append(need, j.Session.PasswordHosts()...)
		}
	}
	if len(need) > 0 {
		slices.Sort(need)
		interactive := stdinTerminal()
		pw, err := vaultPasswords(t, slices.Compact(need), interactive)
		if err != nil {
			if masterEnv == "" && !interactive {
				return nil, diag.fail("vault_locked", err)
			}
			return nil, diag.fail("vault_error", err)
		}
		for _, j := range jobs {
			if j.Session.NeedsVault() {
				if err := j.Session.UsePasswords(pw); err != nil {
					return fail(fmt.Errorf("%s: %w", j.Host, err))
				}
			}
		}
	}
	return jobs, 0
}

func stdinTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func runAll(jobs []app.Prepared, input []byte, stdin io.Reader, parallel int, maxOut int64, mode outputMode, capture, diff, prefix bool, emit func(*runResult), stdout, stderr io.Writer) []runResult {
	results := make([]runResult, len(jobs))
	width := 0
	for _, j := range jobs {
		width = max(width, len(j.Host))
	}
	var mu sync.Mutex
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		r := &results[i]
		r.Host = j.Host
		if prefix && (!capture || emit != nil) {
			r.prefix = fmt.Sprintf("%-*s | ", width, j.Host)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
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
				po, pe = &lineWriter{mu: &mu, w: stdout, pfx: p}, &lineWriter{mu: &mu, w: stderr, pfx: p}
				out, errOut = po, pe
			default:
				out, errOut = stdout, stderr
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
			code, err := j.Session.Run(in, cout, cerr, false)
			r.DurationMs = time.Since(start).Milliseconds()
			c := done()
			if diff {
				oh.Sum(r.outHash[:0])
				eh.Sum(r.errHash[:0])
			}
			r.Exit = code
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
			if errors.Is(err, runner.ErrTimeout) {
				r.ErrorKind, r.Stage = "timeout", "run"
				r.TimedOut, r.Error = true, fmt.Sprintf("timed out after %s", j.Session.Timeout)
			} else if err != nil {
				r.Exit, r.Error = exitNotRun, err.Error()
				r.ErrorKind, r.Stage = "local_error", "run"
			} else if code == 255 {
				r.ErrorKind, r.Stage = "ssh_or_remote_exit", "ssh"
				r.SSHHint = sshHint(diagnostic.String())
			} else if code != 0 {
				r.ErrorKind, r.Stage = "remote_exit", "run"
			}
			if err != nil && !capture {
				fmt.Fprintf(errOut, "sx: %s\n", r.Error)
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
// sharing mu do not mix.
type lineWriter struct {
	mu    *sync.Mutex
	w     io.Writer
	pfx   string
	buf   []byte
	split bool
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	if l.buf == nil {
		l.buf = make([]byte, 0, 65536)
	}
	for len(p) > 0 {
		space := 65536 - len(l.buf)
		part := p[:min(len(p), space)]
		if i := bytes.IndexByte(part, '\n'); i >= 0 {
			l.buf = append(l.buf, part[:i+1]...)
			if !l.split || len(bytes.TrimRight(l.buf, "\r\n")) > 0 {
				l.emit(l.buf)
			}
			l.buf = l.buf[:0]
			l.split = false
			p = p[i+1:]
			continue
		}
		l.buf = append(l.buf, part...)
		p = p[len(part):]
		if len(l.buf) == 65536 {
			end := len(l.buf) - partial(l.buf)
			l.emitChunk(l.buf[:end])
			copy(l.buf, l.buf[end:])
			l.buf = l.buf[:len(l.buf)-end]
			l.split = true
		}
	}
	return n, nil
}

func (l *lineWriter) emit(line []byte) {
	l.emitChunk(bytes.TrimRight(line, "\r\n"))
}

func (l *lineWriter) emitChunk(line []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, "%s%s\n", l.pfx, line)
}

func (l *lineWriter) flush() {
	if len(l.buf) > 0 {
		l.emit(append(l.buf, '\n'))
		l.buf = nil
	}
}
