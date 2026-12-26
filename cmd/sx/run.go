package main

import (
	"cmp"
	"context"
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

func stdinTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
