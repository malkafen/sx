// Command sx is a terminal UI for SSH hosts: pick a host and connect, or
// connect to any address and have it saved.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/secure"
	"github.com/malkafen/sx/internal/sshconfig"
	"github.com/malkafen/sx/internal/ttyio"
	"github.com/malkafen/sx/internal/tui"
)

var version = "dev"

const usage = `usage: sx [-t tenant] [-f filter] [-n name] [target [ssh-options] [-- command]]

sx is a terminal UI for SSH hosts. Without a target it opens the host list.
With a target (saved host, the only saved host whose name contains it, or
[user@]host[:port]) it connects right away and opens the list after ssh exits.
Any address you log in to is saved.

  -t, --tenant <t>   tenant (default: last used, else global); a new tenant
                     is created after confirmation
  -f, --filter <q>   initial filter text
  -n, --name <name>  name to save a new address under (default: the address)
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
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sx", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant, filter, name string
	var showVersion bool
	for _, n := range []string{"t", "tenant"} {
		fs.StringVar(&tenant, n, "", "")
	}
	for _, n := range []string{"f", "filter"} {
		fs.StringVar(&filter, n, "", "")
	}
	for _, n := range []string{"n", "name"} {
		fs.StringVar(&name, n, "", "")
	}
	for _, n := range []string{"v", "version"} {
		fs.BoolVar(&showVersion, n, false, "")
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, usage)
			return 0
		}
		fmt.Fprintf(stderr, "sx: %v\n\n%s", err, usage)
		return exitUsage
	}
	if showVersion {
		fmt.Fprintln(stdout, "sx", version)
		return 0
	}
	if !ttyio.Interactive() {
		fmt.Fprintln(stderr, "sx: needs a terminal (sx is interactive only; for scripts use ssh <tenant>.<host> via the Include)")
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
	if t == config.DefaultTenant {
		if err := config.EnsureTenant(t); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return 1
		}
	}
	o := tui.Options{Tenant: t, Filter: filter, Name: name}
	if rest := fs.Args(); len(rest) > 0 {
		o.Target, o.Args = rest[0], rest[1:]
	}
	if err := tui.Run(o); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return 1
	}
	return 0
}
