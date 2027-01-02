// Command sx is a terminal UI for SSH hosts: pick a host and connect, or
// connect to any address and have it saved.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/secure"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/sshconfig"
	"github.com/malkafen/sx/internal/ttyio"
	"github.com/malkafen/sx/internal/tui"
)

var version string

const usage = `usage: sx [-t tenant] [--preset name] [-f filter] [-n name] [-g groups] [target [ssh-options]]
       sx [-t tenant] [--preset name] target [ssh-options] -- command
       sx -l [--json] [-t tenant] [filter]
       sx run [--dry-run|--diff] [-t tenant] [--preset name] [--json|--ndjson] [-T time] [-M size] [-P n]
              (target | -g groups | --regex pattern | --hosts names) [--and groups] [--exclude groups] -- command
       sx cp [-t tenant] [--preset name] [-T time] [-r] [-p] source... target
       sx cp [--dry-run] [--json] [--atomic] [--verify] [--backup|--no-clobber]
             [--progress] [-g groups | --hosts names | --regex pattern] source target

Terminal UI for SSH hosts. Use an exact saved name or an explicit
address (IP, user@host or host:port), saved after the login. With -- command
sx runs it once without the TUI and exits with its code.

      --preset <name>  use a connection preset of this tenant
  -t, --tenant <t>   tenant (default: last used, else global)
                     required outside the TUI if the last tenant is unavailable
  -f, --filter <q>   initial filter of the host list
  -n, --name <name>  name for a new address
  -g, --groups <g>   groups for the target, comma-separated
  -l, --list         print the matching hosts and exit
      --json         with -l: JSON
  -v, --version      print the version

Place ssh options such as -l user, -p port, -i key, -J jump[,jump...]
and -o Key=Value after the target.
Put sx run options before the target: sx run -T 5 web1 -- uptime.
Quote key paths with spaces in the shell. The TUI can connect with such a
path but cannot save the new host.
With -- command, sx uses the same keepalives as sx run.

Examples:
  sx                                  host list
  sx web1                             connect to a saved host
  sx -n db1 -g prod deploy@192.0.2.5 -p 2222
  sx web1 -- uptime                   run once, no TUI
  sx -l --json -t lab prod            hosts of lab matching "prod"
  sx run -h, sx cp -h                 help on run and cp

Exit: 1 output write failed, 2 sx could not run the command, 3 denied by policy,
64 usage error.
Vault master password without a terminal: SX_MASTER. Keys in sx: ?.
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

type rootOptions struct {
	fs                   *flag.FlagSet
	preset, tenant       string
	filter, name, groups string
	list, asJSON         bool
}

func (opts *rootOptions) parse(args []string) (showVersion bool, err error) {
	fs := flag.NewFlagSet("sx", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	opts.fs = fs
	registerPreset(fs, &opts.preset)
	registerTenant(fs, &opts.tenant)
	for _, n := range []string{"f", "filter"} {
		fs.StringVar(&opts.filter, n, "", "")
	}
	for _, n := range []string{"n", "name"} {
		fs.StringVar(&opts.name, n, "", "")
	}
	for _, n := range []string{"g", "groups"} {
		fs.StringVar(&opts.groups, n, "", "")
	}
	for _, n := range []string{"l", "list"} {
		fs.BoolVar(&opts.list, n, false, "")
	}
	fs.BoolVar(&opts.asJSON, "json", false, "")
	for _, n := range []string{"v", "version"} {
		fs.BoolVar(&showVersion, n, false, "")
	}
	err = fs.Parse(args)
	return showVersion, err
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "run" || args[0] == "cp") {
		if err := secure.NoDump(); err != nil {
			fmt.Fprintln(stderr, "sx: warning:", err)
		}
		if args[0] == "cp" {
			return cpSub(args[1:], stdout, stderr)
		}
		return runSub(args[1:], stdout, stderr)
	}
	var opts rootOptions
	showVersion, err := opts.parse(args)
	if err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, usage)
			return 0
		}
		msg := flagMsg(err)
		if sshFlagError(err) {
			msg += ": ssh options go after the target"
		}
		fmt.Fprintf(stderr, "sx: %s\n%s", msg, synopsis(usage))
		return exitUsage
	}
	if showVersion {
		fmt.Fprintln(stdout, "sx", installedVersion())
		return 0
	}
	return opts.execute(args, stdout, stderr)
}

func (opts *rootOptions) execute(args []string, stdout, stderr io.Writer) int {
	rest := opts.fs.Args()
	if opts.preset != "" && (opts.list || len(rest) == 0) {
		fmt.Fprintln(stderr, "sx: --preset needs a target")
		return exitUsage
	}
	if opts.asJSON && !opts.list {
		fmt.Fprintln(stderr, "sx: --json goes with -l")
		return exitUsage
	}
	if opts.list {
		ctx, streams, stop := runContext(stdout, stderr)
		defer stop()
		if opts.name != "" || opts.groups != "" {
			fmt.Fprintln(streams.stderr, "sx: -n and -g are not for -l")
			return exitUsage
		}
		query := strings.TrimSpace(opts.filter + " " + strings.Join(rest, " "))
		return listHosts(ctx, opts.tenant, query, streams.stdout, runDiagnostics{streams.stderr, opts.asJSON})
	}
	return opts.connect(args, stdout, stderr)
}

func (opts *rootOptions) connect(args []string, stdout, stderr io.Writer) int {
	command, gs, code := validateTarget(opts.fs, opts.groups, stderr)
	if code != 0 {
		return code
	}
	ctx := context.Background()
	if command {
		runCtx, streams, stop := runContext(stdout, stderr)
		defer stop()
		ctx, stdout, stderr = runCtx, streams.stdout, streams.stderr
	}
	if err := secure.NoDump(); err != nil {
		fmt.Fprintln(stderr, "sx: warning:", err)
	}
	if code := syncTenantConfig(ctx, stderr); code != 0 {
		return code
	}
	if command {
		t, code := commandTenant(ctx, opts.tenant, tenantOptions{createGlobal: true}, runDiagnostics{Writer: stderr})
		if code != 0 {
			return code
		}
		rest := opts.fs.Args()
		return runCommand(ctx, commandRequest(t, opts.preset, rest[0], rest[1:]), commandLimits{}, stdout, stderr)
	}
	return opts.openTUI(args, gs, stderr)
}

func (opts *rootOptions) openTUI(args, groups []string, stderr io.Writer) int {
	t := config.CurrentTenant(opts.tenant)
	if err := config.ValidateTenant(t); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitUsage
	}
	if t == config.DefaultTenant {
		if err := config.EnsureTenant(t); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return exitNotRun
		}
	}
	pfx, err := config.LoadPrefix()
	if err != nil {
		fmt.Fprintf(stderr, "sx: %v; using %s\n", err, config.DefaultPrefix)
	}
	o := tui.Options{Tenant: t, Preset: opts.preset, Filter: opts.filter, Name: opts.name, Groups: groups, Prefix: pfx.Key, Stats: config.StatsEnabled()}
	if rest := opts.fs.Args(); len(rest) > 0 {
		o.Target, o.Args = rest[0], rest[1:]
	}
	return startTUI(args, opts.fs, o, stderr)
}

func commandMode(rest []string, stderr io.Writer) (bool, int) {
	if len(rest) == 0 {
		return false, 0
	}
	cmd, separated, misplaced := targetCommand(rest[1:])
	command := len(cmd) > 0
	switch {
	case misplaced != "":
		fmt.Fprintf(stderr, "sx: %s goes before the target in sx run\n", misplaced)
		return false, exitUsage
	case command && blankCommand(cmd):
		fmt.Fprintln(stderr, "sx: the command is empty")
		return false, exitUsage
	case !command && separated:
		fmt.Fprintln(stderr, "sx: a command is needed after --")
		return false, exitUsage
	}
	return command, 0
}

func validateTarget(fs *flag.FlagSet, groups string, stderr io.Writer) (bool, []string, int) {
	rest := fs.Args()
	command, code := commandMode(rest, stderr)
	if code != 0 {
		return false, nil, code
	}
	listFlag := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "n", "name", "f", "filter", "g", "groups":
			listFlag = true
		}
	})
	if command && listFlag {
		fmt.Fprintln(stderr, "sx: -n, -f and -g are for the host list, not with a command")
		return false, nil, exitNotRun
	}
	gs, err := config.ParseGroups(groups)
	if err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return false, nil, exitUsage
	}
	if len(gs) > 0 && len(rest) == 0 {
		fmt.Fprintln(stderr, "sx: -g needs a target")
		return false, nil, exitUsage
	}
	if !command && !ttyio.Interactive() {
		fmt.Fprintln(stderr, "sx: needs a terminal; without one: sx host -- command")
		return false, nil, exitUsage
	}
	return command, gs, 0
}

func startTUI(args []string, fs *flag.FlagSet, o tui.Options, stderr io.Writer) int {
	switch {
	case underServer:
		o.Control = os.NewFile(server.ControlFd, "sx-control")
	case config.DetachEnabled() && os.Getenv(server.InsideEnv) == "":
		explicit := fs.NArg() > 0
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
		fmt.Fprintln(ttyio.Foreground(stderr), "sx:", err)
		return 1
	}
	return 0
}

func syncTenantConfig(ctx context.Context, stderr io.Writer) int {
	if moved, err := app.MigrateDefault(ctx); err != nil {
		if err == context.Canceled {
			return exitNotRun
		}
		fmt.Fprintln(stderr, "sx: migrate tenant default -> global:", err)
		return 1
	} else if moved {
		_ = sshconfig.Regenerate()
	} else {
		_ = sshconfig.SyncContext(ctx)
	}
	return 0
}

// synopsis is the "usage:" lines of the help text u.
func synopsis(u string) string {
	s, _, _ := strings.Cut(u, "\n\n")
	return s + "\n"
}

// flagMsg is a short form of an error of package flag.
func flagMsg(err error) string {
	s := err.Error()
	if f, ok := strings.CutPrefix(s, "flag provided but not defined: "); ok {
		return "unknown option " + f
	}
	if f, ok := strings.CutPrefix(s, "flag needs an argument: "); ok {
		return f + " needs a value"
	}
	for _, p := range []string{"invalid value ", "invalid boolean value "} {
		if rest, ok := strings.CutPrefix(s, p); ok {
			// The value is always printed with %q, so read it as a quoted
			// string instead of searching for a " for " separator: the value
			// itself may contain " for flag ".
			v, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return s
			}
			f := strings.TrimPrefix(rest[len(v):], " for ")
			f, _, _ = strings.Cut(strings.TrimPrefix(f, "flag "), ":")
			return fmt.Sprintf("bad value %s for %s", v, f)
		}
	}
	return s
}

func sshFlagError(err error) bool {
	const prefix = "flag provided but not defined: -"
	name, ok := strings.CutPrefix(err.Error(), prefix)
	return ok && len(name) == 1 && strings.ContainsAny(name, "46AaBbCcDEeFfGgIiJKkLlMmNnOoPpQqRSwTtVvWwXxYy")
}

func registerTenant(fs *flag.FlagSet, tenant *string) {
	for _, n := range []string{"t", "tenant"} {
		fs.Func(n, "", func(v string) error {
			if strings.TrimSpace(v) == "" {
				return errors.New("empty tenant")
			}
			*tenant = v
			return nil
		})
	}
}

func registerPreset(fs *flag.FlagSet, preset *string) {
	fs.Func("preset", "", func(v string) error {
		if err := config.ValidatePresetName(v); err != nil {
			return err
		}
		*preset = v
		return nil
	})
}
