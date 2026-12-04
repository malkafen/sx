package main

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/malkafen/sx/internal/app"
)

const cpUsage = `usage: sx cp [-t tenant] [-r] [-p] source... target

Copies files with scp between this machine and a saved host, written as
host:path (a unique part of the name works as for sx target). Jump hosts,
keys and passwords from the vault are used as for ssh; without a terminal
the master password comes from SX_MASTER. A local path with a colon is
written as ./a:b. Exit: scp's code; 2 when sx could not run it.

  -t, --tenant <t>   tenant (default: last used, else global)
  -r                 copy directories recursively
  -p                 keep modification times and modes
  -h, --help         this help
`

// remoteRe matches host:path; a host has no slash.
var remoteRe = regexp.MustCompile(`^([^/:]+):(.*)$`)

// cpSub is sx cp.
func cpSub(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sx cp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant string
	var recursive, preserve bool
	for _, n := range []string{"t", "tenant"} {
		fs.StringVar(&tenant, n, "", "")
	}
	fs.BoolVar(&recursive, "r", false, "")
	fs.BoolVar(&preserve, "p", false, "")
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "sx cp: %s\n\n%s", msg, cpUsage)
		return exitUsage
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, cpUsage)
			return 0
		}
		return usageErr(err.Error())
	}
	ops := fs.Args()
	if len(ops) < 2 {
		return usageErr("a source and a target are needed")
	}
	t, code := commandTenant(tenant, stderr)
	if code != 0 {
		return code
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "sx:", err)
		return exitNotRun
	}
	hosts, err := app.Hosts(t)
	if err != nil {
		return fail(err)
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
		q, names := app.ResolveTarget(m[1], "", hosts)
		if len(names) > 1 {
			return fail(fmt.Errorf("%d hosts match %q: %s", len(names), m[1], strings.Join(names, ", ")))
		}
		if !saved(q, hosts) {
			return fail(fmt.Errorf("%s is not a saved host of tenant %s (connect once with sx to save it)", m[1], t))
		}
		if host != "" && q != host {
			return fail(fmt.Errorf("one remote host per copy: %s and %s", host, q))
		}
		host = q
		remotes = append(remotes, remote{i, m[2]})
	}
	if host == "" {
		return usageErr("no remote path: write it as host:path")
	}
	s, err := app.Prepare(app.Request{Tenant: t, Target: host})
	if err != nil {
		return fail(err)
	}
	interactive := stdinTerminal()
	if s.NeedsVault() {
		pw, err := vaultPasswords(t, s.PasswordHosts(), interactive)
		if err == nil {
			err = s.UsePasswords(pw)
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
	code, err = s.Copy(scpArgs, stdout, stderr, interactive)
	if err != nil {
		return fail(err)
	}
	return code
}

func saved(name string, hosts []app.HostView) bool {
	for _, h := range hosts {
		if h.Name == name {
			return true
		}
	}
	return false
}
