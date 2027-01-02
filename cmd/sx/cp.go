package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
)

const cpUsage = `usage: sx cp [--dry-run] [--json] [--atomic] [--verify] [--no-clobber|--backup] [--progress] [-t tenant] [--preset name] [-T time] [-r] [-p] source... target

Copies between here and one saved host, written name:path.
Use --hosts, -g or --regex for one file and a path without a host prefix.
Use the exact saved name. Jumps, keys and vault passwords work as for ssh.
All files use the same saved address and jump hosts throughout the copy.
If ssh -G reports no positive ServerAliveInterval, sx sets it to 10 seconds.

  -P, --parallel <n>   maximum simultaneous uploads per selection (default 10)
  -g, --groups <list>  upload to hosts in any listed group
      --and <list>     require every listed group
      --exclude <list> skip hosts in any listed group
      --regex <regexp> match entire saved names
      --hosts <names>  upload to comma-separated saved names (exit 1 on transfer failure)
      --progress       show file byte counts on stderr (implies --atomic)
      --backup         save the previous file as PATH.bak (implies --atomic)
      --no-clobber     require a new destination file (implies --atomic)
      --verify         check SHA-256 before replacement (implies --atomic)
      --atomic         replace one file after a successful transfer
      --json           write one copy report to stdout
      --dry-run        check paths and policy offline, without opening the vault
      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>     tenant (default: last used, else global)
                       required outside the TUI if the last tenant is unavailable
  -T, --timeout <time> limit the whole copy after vault unlock, including ssh -G
                       Use 30 (seconds), 90s or 5m. A partial file can remain.
  -r                   copy directories
  -p                   keep times and modes

Examples:
  sx cp -g web --exclude maintenance --dry-run ./app /tmp/app
  sx cp --hosts web1,web2 ./app.tar.gz /tmp/
  sx cp -T 5m ./app.tar.gz web1:/tmp/
  sx cp web1:a.conf web1:b.conf ./
  sx cp -r db1:/var/log/nginx ./logs
  sx cp ./a:b web1:/tmp/             a local path with ":" starts with ./

Exit: scp's, 124 timed out, 2 could not run scp, 3 denied by policy, 64 usage error.
Without a terminal on stdin, timeouts and signals stop local SSH jumps too.
If sx cannot write scp's messages, it exits 1.
SIGINT, SIGTERM or SIGHUP during vault unlock stops the copy with exit 2.
Vault master password without a terminal: SX_MASTER.
`

// remoteRe matches host:path; a host has no slash.
var remoteRe = regexp.MustCompile(`(?s)^([^/:]+):(.*)$`)

type copyCommand struct {
	runOptions
	result                              *copyResult
	results                             []copyResult
	recursive, preserve, atomic, verify bool
	noClobber, backup, progress         bool
	progressOut                         io.Writer
}

func copyUsageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "sx cp: %s\n%s", msg, synopsis(cpUsage))
	return exitUsage
}

func cpSub(args []string, stdout, stderr io.Writer) int {
	ctx, streams, stop := runContext(stdout, stderr)
	defer stop()
	var c copyCommand
	fs := c.flags()
	err := fs.Parse(args)
	if err == flag.ErrHelp {
		fmt.Fprint(streams.stdout, cpUsage)
		return 0
	}
	if c.progress {
		c.progressOut = streams.stderr
	}
	if !c.asJSON {
		return c.executeCopy(ctx, fs, args, err, streams)
	}
	c.result = &copyResult{}
	code := c.executeCopy(ctx, fs, args, err, runStreams{stdout: io.Discard, stderr: io.Discard})
	return c.writeReport(ctx, streams.stdout, func(out io.Writer) int {
		return c.reportCopy(out, code)
	})
}

func (c *copyCommand) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("sx cp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	c.registerSelectionFlags(fs)
	c.registerParallel(fs)
	fs.BoolVar(&c.progress, "progress", false, "")
	fs.BoolVar(&c.backup, "backup", false, "")
	fs.BoolVar(&c.noClobber, "no-clobber", false, "")
	fs.BoolVar(&c.verify, "verify", false, "")
	fs.BoolVar(&c.atomic, "atomic", false, "")
	fs.BoolVar(&c.asJSON, "json", false, "")
	fs.BoolFunc("dry-run", "", c.setDryRun)
	registerPreset(fs, &c.preset)
	registerTimeout(fs, &c.timeout)
	registerTenant(fs, &c.tenant)
	fs.BoolVar(&c.recursive, "r", false, "")
	fs.BoolVar(&c.preserve, "p", false, "")
	return fs
}

func (c *copyCommand) executeCopy(ctx context.Context, fs *flag.FlagSet, args []string, err error, streams runStreams) int {
	stdout, stderr := streams.stdout, streams.stderr
	if err != nil {
		return copyUsageError(stderr, flagMsg(err))
	}
	c.atomic = c.atomic || c.stagedCopy()
	c.rest = fs.Args()
	if msg := c.validateArgs(args, fs); msg != "" {
		return copyUsageError(stderr, msg)
	}
	if msg := c.validateGroups(); msg != "" {
		return copyUsageError(stderr, msg)
	}
	if msg := c.checkParallel(fs); msg != "" {
		return copyUsageError(stderr, msg)
	}
	if msg := c.safetyFlags(args); msg != "" {
		return copyUsageError(stderr, msg)
	}
	ops := c.rest
	if len(ops) < 2 {
		return copyUsageError(stderr, "a source and a target are needed")
	}
	opts := tenantOptions{createGlobal: !c.dryRun, syncMissing: !c.dryRun}
	t, code := commandTenant(ctx, c.tenant, opts, runDiagnostics{Writer: stderr})
	if code != 0 {
		return code
	}
	if c.sel.Active() {
		return c.copyGroup(ctx, t, streams)
	}
	return c.run(ctx, t, ops, stdout, stderr)
}

type copyRemote struct {
	i    int
	path string
}

func copyRemotes(ops []string) (string, []copyRemote, error) {
	host := ""
	var remotes []copyRemote
	for i, op := range ops {
		m := remoteRe.FindStringSubmatch(op)
		if m == nil {
			continue
		}
		q := m[1]
		if host != "" && q != host {
			return "", nil, fmt.Errorf("one remote host per copy: %s and %s", host, q)
		}
		host = q
		remotes = append(remotes, copyRemote{i, m[2]})
	}
	return host, remotes, nil
}

func (c *copyCommand) run(ctx context.Context, tenant string, ops []string, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sx:", err)
		return failureCode(err)
	}
	host, remotes, err := copyRemotes(ops)
	if err != nil {
		return fail(err)
	}
	if host == "" {
		return copyUsageError(stderr, "no remote path: write it as host:path")
	}
	s, err := c.prepare(ctx, tenant, host)
	if err == context.Canceled {
		return fail(runner.ErrNotRun)
	}
	if err != nil {
		return fail(err)
	}
	if c.asJSON {
		c.result.Host = s.Label()
		c.result.Direction = copyDirection(remotes, len(ops)-1)
	}
	if msg := c.validateFile(remotes); msg != "" {
		return copyUsageError(stderr, msg)
	}
	if err := c.checkPolicy(s, remotes); err != nil {
		return fail(err)
	}
	if c.dryRun {
		return c.writeReport(ctx, stdout, func(out io.Writer) int {
			return c.preview(s, remotes, out, stderr)
		})
	}
	return c.transfer(ctx, s, remotes, stdout, stderr)
}

func (c copyCommand) transfer(ctx context.Context, s *app.CopySession, remotes []copyRemote, stdout, stderr io.Writer) int {
	interactive := stdinTerminal()
	var err error
	var pw map[string]string
	if s.NeedsVault() {
		pw, err = readPasswords(ctx, s.PasswordHosts(), interactive, s.Passwords)
		if ctx.Err() != nil {
			if c.result != nil {
				c.result.interrupted = true
			}
			err = runner.ErrNotRun
		}
		if err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return failureCode(err)
		}
	}
	job := copyJob{c, s, remotes, pw, app.CopyOptions{Interactive: interactive}}
	return job.execute(ctx, stdout, stderr)
}

func (job copyJob) execute(ctx context.Context, stdout, stderr io.Writer) int {
	c := &job.copyCommand
	if c.result != nil {
		c.result.Stage = "transfer"
	}
	if c.progress {
		stderr = c.progressOut
	}
	h := hostContext(ctx, time.Duration(c.timeout), stdout, stderr)
	defer h.stop()
	stdout, stderr = c.copyStreams(h)
	if c.sel.Active() {
		stderr = io.Discard
	}
	job.options.Stdout, job.options.Stderr = stdout, stderr
	code, err := job.copy(h.ctx)
	if c.result != nil {
		_, finalErr := h.result(code, err)
		c.result.classify(ctx, finalErr)
		if c.progress && code == 0 && err == nil && (c.result.TimedOut || h.writeErr != nil) {
			c.result.Stage = "progress"
		}
	}
	return h.commandExit(ctx, job.session.Label(), code, err, stderr)
}

func (c copyCommand) scpArgs(s *app.CopySession, ops []string, remotes []copyRemote) []string {
	var scpArgs []string
	if c.recursive {
		scpArgs = append(scpArgs, "-r")
	}
	if c.preserve {
		scpArgs = append(scpArgs, "-p")
	}
	for _, r := range remotes {
		ops[r.i] = s.RemotePath(r.path)
	}
	return append(append(scpArgs, "--"), ops...)
}

func (c copyCommand) checkPolicy(s *app.CopySession, remotes []copyRemote) error {
	for _, r := range remotes {
		if err := s.CheckCopy(r.i == len(c.rest)-1, r.path); err != nil {
			return err
		}
	}
	if c.backup && remotes[0].i == 1 {
		if err := s.CheckCopy(true, remotes[0].path+".bak"); err != nil {
			return err
		}
	}
	if c.verify || c.atomic && remotes[0].i == 1 {
		return app.CheckRun([]*app.Session{s.Session}, true)
	}
	return nil
}
