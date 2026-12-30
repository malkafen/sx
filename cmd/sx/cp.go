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

const cpUsage = `usage: sx cp [-t tenant] [--preset name] [-T time] [-r] [-p] source... target

Copies with scp between here and one saved host, written name:path.
Use the exact saved name. Jumps, keys and vault passwords work as for ssh.
All files use the same saved address and jump hosts throughout the copy.
If ssh -G reports no positive ServerAliveInterval, sx sets it to 10 seconds.

      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>     tenant (default: last used, else global)
                       required outside the TUI if the last tenant is unavailable
  -T, --timeout <time> limit the whole copy after vault unlock, including ssh -G
                       Use 30 (seconds), 90s or 5m. A partial file can remain.
  -r                   copy directories
  -p                   keep times and modes

Examples:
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

func cpSub(args []string, stdout, stderr io.Writer) int {
	ctx, stdout, stderr, stop := runContext(stdout, stderr)
	defer stop()
	fs := flag.NewFlagSet("sx cp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var preset string
	registerPreset(fs, &preset)
	var tenant string
	var recursive, preserve bool
	var timeout timeoutFlag
	registerTimeout(fs, &timeout)
	registerTenant(fs, &tenant)
	fs.BoolVar(&recursive, "r", false, "")
	fs.BoolVar(&preserve, "p", false, "")
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "sx cp: %s\n%s", msg, synopsis(cpUsage))
		return exitUsage
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, cpUsage)
			return 0
		}
		return usageErr(flagMsg(err))
	}
	ops := fs.Args()
	if len(ops) < 2 {
		return usageErr("a source and a target are needed")
	}
	opts := tenantOptions{createGlobal: true, syncMissing: true}
	t, code := commandTenant(ctx, tenant, opts, runDiagnostics{Writer: stderr})
	if code != 0 {
		return code
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sx:", err)
		return failureCode(err)
	}
	host := ""
	type remote struct {
		i    int
		path string
	}
	var remotes []remote
	for i, op := range ops {
		m := remoteRe.FindStringSubmatch(op)
		if m == nil {
			continue
		}
		q := m[1]
		if host != "" && q != host {
			return fail(fmt.Errorf("one remote host per copy: %s and %s", host, q))
		}
		host = q
		remotes = append(remotes, remote{i, m[2]})
	}
	if host == "" {
		return usageErr("no remote path: write it as host:path")
	}
	s, err := app.PrepareCopy(ctx, t, preset, host)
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
	var scpArgs []string
	if recursive {
		scpArgs = append(scpArgs, "-r")
	}
	if preserve {
		scpArgs = append(scpArgs, "-p")
	}
	for _, r := range remotes {
		ops[r.i] = s.RemotePath(r.path)
	}
	scpArgs = append(append(scpArgs, "--"), ops...)
	h := hostContext(ctx, time.Duration(timeout), stdout, stderr)
	defer h.stop()
	stdout, stderr = h.streams(0)
	code, err = s.Copy(h.ctx, scpArgs, pw, app.CopyOptions{Stdout: stdout, Stderr: stderr, Interactive: interactive})
	return h.commandExit(ctx, s.Label(), time.Duration(timeout), code, err, stderr)
}
