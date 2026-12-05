// Command sx is a terminal UI for SSH hosts: pick a host and connect, or
// connect to any address and have it saved.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/secure"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/sshconfig"
	"github.com/malkafen/sx/internal/ttyio"
	"github.com/malkafen/sx/internal/tui"
)

var version = "dev"

const usage = `usage: sx [-t tenant] [-f filter] [-n name] [-g groups] [target [ssh-options] [-- command]]
       sx -l [--json] [-t tenant] [filter]
       sx run [-t tenant] [--json] [-P n] (target [ssh-options] | -g groups) -- command
       sx cp [-t tenant] [-r] [-p] source... target   (remote paths: host:path)

sx is a terminal UI for SSH hosts. Without a target it opens the host list.
With a target (saved host, the only saved host whose name contains it, or
[user@]host[:port]) it connects right away and opens the list after ssh exits.
Any address you log in to is saved. sx keeps running when its terminal
closes or on the prefix key then d; sx attaches to it again, and a target,
-t or -f opens in the running sx.

With a target and a command (after -- or the ssh options) sx runs the
command once without the TUI and exits with its code; it works without a
terminal too (then ssh questions and vault passwords are not available).
A new address is not saved. Exit 2: sx could not run the command;
other command-line usage errors exit 64. Hosts with a password from the
vault need its master password: asked on the terminal, or from SX_MASTER.

  -t, --tenant <t>   tenant (default: last used, else global); a new tenant
                     is created after confirmation
  -f, --filter <q>   initial filter text
  -n, --name <name>  name to save a new address under (default: the address)
  -g, --groups <g>   groups of the target, comma-separated: set on a new
                     address, added to a saved host after the login
  -l, --list         print the hosts of the tenant matching the filter
                     (fuzzy: name, address, groups, note) and exit
      --json         with -l: JSON for scripts and agents
  -v, --version      print the version
  -h, --help         this help

ssh options after the target: -l user, -p port, -i key, -J jump (a host of
the same tenant), -o Key=Value (allowed options only); others go to ssh as is.

Press ? in sx for the keys.
`

const exitUsage = 64

func main() {
	if askpass.IsClient() {
		os.Exit(askpass.ClientMain(os.Args[1:]))
	}
	masterEnv = os.Getenv(MasterEnv)
	os.Unsetenv(MasterEnv) // not for ssh, local shells or the server
	role := os.Getenv(server.RoleEnv)
	os.Unsetenv(server.RoleEnv)
	if role == "server" {
		os.Exit(serve(os.Args[1:]))
	}
	underServer = role == "tui"
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "run" || args[0] == "cp") {
		if err := secure.NoDump(); err != nil {
			fmt.Fprintln(stderr, "sx: warning:", err)
		}
		_ = sshconfig.Sync()
		if args[0] == "cp" {
			return cpSub(args[1:], stdout, stderr)
		}
		return runSub(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("sx", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant, filter, name, groups string
	var showVersion, list, asJSON bool
	for _, n := range []string{"t", "tenant"} {
		fs.StringVar(&tenant, n, "", "")
	}
	for _, n := range []string{"f", "filter"} {
		fs.StringVar(&filter, n, "", "")
	}
	for _, n := range []string{"n", "name"} {
		fs.StringVar(&name, n, "", "")
	}
	for _, n := range []string{"g", "groups"} {
		fs.StringVar(&groups, n, "", "")
	}
	for _, n := range []string{"l", "list"} {
		fs.BoolVar(&list, n, false, "")
	}
	fs.BoolVar(&asJSON, "json", false, "")
	for _, n := range []string{"v", "version"} {
		fs.BoolVar(&showVersion, n, false, "")
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, usage)
			return 0
		}
		fmt.Fprintf(stderr, "sx: %v\n", err)
		if sshFlagError(err) {
			fmt.Fprintln(stderr, "sx: ssh options go after the target")
		}
		fmt.Fprintf(stderr, "\n%s", usage)
		return exitUsage
	}
	if showVersion {
		fmt.Fprintln(stdout, "sx", version)
		return 0
	}
	rest := fs.Args()
	if asJSON && !list {
		fmt.Fprintln(stderr, "sx: --json goes with -l")
		return exitUsage
	}
	if list {
		if name != "" || groups != "" {
			fmt.Fprintln(stderr, "sx: -n and -g are not for -l")
			return exitUsage
		}
		t := config.CurrentTenant(tenant)
		if err := config.ValidateTenant(t); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return exitUsage
		}
		return listHosts(t, strings.TrimSpace(filter+" "+strings.Join(rest, " ")), asJSON, stdout, stderr)
	}
	command := len(rest) > 0 && hasCommand(rest[1:])
	listFlag := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "n", "name", "f", "filter", "g", "groups":
			listFlag = true
		}
	})
	if command && listFlag {
		fmt.Fprintln(stderr, "sx: -n, -f and -g are for the host list, not with a command")
		return exitNotRun
	}
	gs, err := config.ParseGroups(groups)
	if err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitUsage
	}
	if len(gs) > 0 && len(rest) == 0 {
		fmt.Fprintln(stderr, "sx: -g needs a target")
		return exitUsage
	}
	if !command && !ttyio.Interactive() {
		fmt.Fprintln(stderr, "sx: needs a terminal (without one only `sx [-t tenant] host -- command` runs)")
		return exitUsage
	}
	if err := secure.NoDump(); err != nil {
		fmt.Fprintln(stderr, "sx: warning:", err)
	}
	if moved, err := config.MigrateDefault(); err != nil {
		fmt.Fprintln(stderr, "sx: migrate tenant default -> global:", err)
		return 1
	} else if moved {
		_ = sshconfig.Regenerate()
	} else {
		_ = sshconfig.Sync()
	}
	t := config.CurrentTenant(tenant)
	if err := config.ValidateTenant(t); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitUsage
	}
	if t == config.DefaultTenant || command {
		if err := config.EnsureTenant(t); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return exitNotRun
		}
	}
	if command {
		return runCommand(t, rest[0], rest[1:], stdout, stderr)
	}
	pfx, err := config.LoadPrefix()
	if err != nil {
		fmt.Fprintf(stderr, "sx: %v; using %s\n", err, config.DefaultPrefix)
	}
	o := tui.Options{Tenant: t, Filter: filter, Name: name, Groups: gs, Prefix: pfx.Key, Stats: config.StatsEnabled()}
	if len(rest) > 0 {
		o.Target, o.Args = rest[0], rest[1:]
	}
	switch {
	case underServer:
		o.Control = os.NewFile(server.ControlFd, "sx-control")
	case config.DetachEnabled() && os.Getenv(server.InsideEnv) == "":
		explicit := len(rest) > 0
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "t", "tenant", "f", "filter":
				explicit = true
			}
		})
		return attach(args, o, explicit, stderr)
	}
	if rs := config.RestoreSettings(); rs.Layout {
		// another sx holding the lock restores and saves; this one does neither
		st := resurrect.NewStore(rs)
		release, err := st.Lock()
		switch {
		case err == nil:
			o.Restore = st
			defer release()
		case !errors.Is(err, resurrect.ErrLocked):
			o.RestoreErr = err
		}
	}
	if err := tui.Run(o); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return 1
	}
	return 0
}

func sshFlagError(err error) bool {
	const prefix = "flag provided but not defined: -"
	name, ok := strings.CutPrefix(err.Error(), prefix)
	return ok && len(name) == 1 && strings.ContainsAny(name, "46AaBbCcDEeFfGgIiJKkLlMmNnOoPpQqRSwTtVvWwXxYy")
}
