package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/transfer"
)

const cpUsage = `usage: sx cp [-t tenant] [--preset name] [-T time] [-r] [-p] source... target
       sx cp [options] file host:path | host:path file
       sx cp [options] (-g groups | --hosts names | --regex pattern) file path

Copies between here and a saved host, written name:path.
Use the exact saved name. Jumps, keys and vault passwords work as for ssh.
All files use the same saved address and jump hosts throughout the copy.
If ssh -G reports no positive ServerAliveInterval, sx sets it to 10 seconds.

      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>     tenant (default: last used, else global)
                       required outside the TUI if the last tenant is unavailable
  -T, --timeout <time> limit the whole copy after vault unlock, including ssh -G
                       Use 30 (seconds), 90s or 5m. Plain scp may leave partial files.
  -r                   copy directories
  -p                   keep times and modes

For one regular file, the following options use atomic SFTP transfers.
Put options before paths. Group copies upload to each selected host.
      --dry-run        preview direction, paths and routes without ssh or vault access
      --json           write a JSON array of per-host results, or a preview
      --atomic         stage beside the target and replace it in one rename
      --verify         compare SHA-256 with the staged file before replacement
      --no-clobber     fail if the destination exists
      --backup         keep the previous file under a unique .bak.* name
      --progress       report transferred bytes on stderr
  -g, --groups <g>     match any of the listed groups
      --hosts <names>  comma-separated exact names
      --regex <expr>   match full saved names
      --and <groups>   require every listed group
      --exclude <g>    skip hosts in any listed group
  -P, --parallel <n>   hosts at a time (default 10), -T applies per host

Examples:
  sx cp --atomic --verify --backup --json config.yaml web1:/opt/app/config.yaml
  sx cp --dry-run -g web config.yaml /opt/app/config.yaml
  sx cp -T 5m ./app.tar.gz web1:/tmp/
  sx cp web1:a.conf web1:b.conf ./
  sx cp -r db1:/var/log/nginx ./logs
  sx cp ./a:b web1:/tmp/             a local path with ":" starts with ./

Exit: scp's or 1 on transfer failure, 124 timed out, 2 could not start,
3 denied by policy, 64 usage error. A group exits 1 if any copy fails.
Without a terminal on stdin, timeouts and signals stop local SSH jumps too.
If sx cannot write scp's messages, it exits 1.
SIGINT, SIGTERM or SIGHUP during vault unlock stops the copy with exit 2.
Vault master password without a terminal: SX_MASTER.
`

// remoteRe matches host:path; a host has no slash.
var remoteRe = regexp.MustCompile(`(?s)^([^/:]+):(.*)$`)

type copyCommand struct {
	runOptions
	recursive, preserve bool
	atomic, progress    bool
	file                transfer.File
	host                string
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
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(streams.stdout, cpUsage)
			return 0
		}
		return copyUsageError(streams.stderr, flagMsg(err))
	}
	c.rest = fs.Args()
	if msg := c.validateCopy(args, fs); msg != "" {
		return copyUsageError(streams.stderr, msg)
	}
	opts := tenantOptions{createGlobal: !c.dryRun, syncMissing: !c.dryRun}
	diag := runDiagnostics{streams.stderr, c.asJSON}
	t, code := commandTenant(ctx, c.tenant, opts, diag)
	if code != 0 {
		return code
	}
	if c.dryRun || c.staged() {
		return c.transfer(ctx, t, streams, diag)
	}
	return c.run(ctx, t, c.rest, streams.stdout, streams.stderr)
}

func (c *copyCommand) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("sx cp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPreset(fs, &c.preset)
	registerTimeout(fs, &c.timeout)
	registerTenant(fs, &c.tenant)
	c.registerSelectionFlags(fs)
	fs.BoolVar(&c.recursive, "r", false, "")
	fs.BoolVar(&c.preserve, "p", false, "")
	fs.BoolFunc("dry-run", "", c.setDryRun)
	fs.BoolVar(&c.asJSON, "json", false, "")
	fs.BoolVar(&c.atomic, "atomic", false, "")
	fs.BoolVar(&c.file.Verify, "verify", false, "")
	fs.BoolVar(&c.file.NoClobber, "no-clobber", false, "")
	fs.BoolVar(&c.file.Backup, "backup", false, "")
	fs.BoolVar(&c.progress, "progress", false, "")
	return fs
}

func (c *copyCommand) staged() bool {
	return c.asJSON || c.atomic || c.progress || c.file.Verify ||
		c.file.NoClobber || c.file.Backup || c.sel.Active()
}

func (c *copyCommand) validateCopy(args []string, fs *flag.FlagSet) string {
	if msg := c.validateArgs(args, fs); msg != "" {
		return msg
	}
	if msg := c.validateGroups(); msg != "" {
		return msg
	}
	if msg := c.validateOperands(fs); msg != "" {
		return msg
	}
	prefix := args[:len(args)-len(c.rest)]
	if msg := c.checkProtections(prefix); msg != "" {
		return msg
	}
	if len(prefix) == 0 || prefix[len(prefix)-1] != "--" {
		if msg := misplacedCopyFlag(c.rest); msg != "" {
			return msg
		}
	}
	if c.dryRun || c.staged() {
		return c.parseFile()
	}
	return ""
}

// A selector can consume a protection flag as its own value.
func (c *copyCommand) checkProtections(prefix []string) string {
	for _, arg := range prefix {
		var enabled bool
		switch arg {
		case "--atomic", "-atomic":
			enabled = c.atomic
		case "--backup", "-backup":
			enabled = c.file.Backup
		case "--no-clobber", "-no-clobber":
			enabled = c.file.NoClobber
		case "--verify", "-verify":
			enabled = c.file.Verify
		default:
			continue
		}
		if !enabled {
			return "missing or conflicting " + arg + " option"
		}
	}
	return ""
}

func (c *copyCommand) validateOperands(fs *flag.FlagSet) string {
	if c.parallel < 1 {
		return "-P needs a number from 1"
	}
	if !c.sel.Active() && len(c.sel.Require)+len(c.sel.Exclude) > 0 {
		return "--and and --exclude need -g, --hosts or --regex"
	}
	if len(c.rest) < 2 {
		return "a source and a target are needed"
	}
	var misplaced string
	fs.Visit(func(f *flag.Flag) {
		if (f.Name == "P" || f.Name == "parallel") && !c.sel.Active() {
			misplaced = "-P needs -g, --hosts or --regex"
		}
	})
	return misplaced
}

func misplacedCopyFlag(ops []string) string {
	for _, op := range ops {
		name, _, _ := strings.Cut(op, "=")
		switch strings.TrimLeft(name, "-") {
		case "dry-run", "json", "atomic", "verify", "backup", "no-clobber", "progress":
			if strings.HasPrefix(op, "-") {
				return name + " goes before paths"
			}
		}
	}
	return ""
}

func (c *copyCommand) parseFile() string {
	if c.recursive || len(c.rest) != 2 {
		return "file options need one regular file without -r"
	}
	f := &c.file
	if f.NoClobber && f.Backup {
		return "choose --no-clobber or --backup"
	}
	f.Source, f.Target, f.Preserve = c.rest[0], c.rest[1], c.preserve
	if f.Source == "" || f.Target == "" {
		return "empty path"
	}
	if msg := c.directionPaths(); msg != "" {
		return msg
	}
	if f.Target == "" {
		f.Target = "."
	}
	if f.Source == "" {
		return "empty source path"
	}
	return ""
}

func (c *copyCommand) directionPaths() string {
	f := &c.file
	src := remoteRe.FindStringSubmatch(f.Source)
	dst := remoteRe.FindStringSubmatch(f.Target)
	switch {
	case c.sel.Active():
		if src != nil || dst != nil {
			return "selection needs a local file and a remote path without a host"
		}
		f.Upload, f.Target = true, strings.TrimPrefix(f.Target, ":")
	case src == nil && dst != nil:
		c.host, f.Upload, f.Target = dst[1], true, dst[2]
	case src != nil && dst == nil:
		c.host, f.Source = src[1], src[2]
	default:
		return "write one remote path as host:path"
	}
	return ""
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

func (c copyCommand) run(ctx context.Context, tenant string, ops []string, stdout, stderr io.Writer) int {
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
	s, err := app.PrepareCopy(ctx, tenant, c.preset, host)
	if err == context.Canceled {
		return fail(runner.ErrNotRun)
	}
	if err != nil {
		return fail(err)
	}
	for _, r := range remotes {
		if err := s.CheckCopy(r.i == len(ops)-1, r.path); err != nil {
			return fail(err)
		}
	}
	interactive := stdinTerminal()
	var pw map[string]string
	if s.NeedsVault() {
		pw, err = readPasswords(ctx, s.PasswordHosts(), interactive, s.Passwords)
		if ctx.Err() != nil {
			return fail(runner.ErrNotRun)
		}
		if err != nil {
			return fail(err)
		}
	}
	scpArgs := c.scpArgs(s, ops, remotes)
	h := hostContext(ctx, time.Duration(c.timeout), stdout, stderr)
	defer h.stop()
	stdout, stderr = h.streams(0)
	code, err := s.Copy(h.ctx, scpArgs, pw, app.CopyOptions{Stdout: stdout, Stderr: stderr, Interactive: interactive})
	return h.commandExit(ctx, s.Label(), code, err, stderr)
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
