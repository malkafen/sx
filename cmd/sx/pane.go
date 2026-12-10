package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/tui"
)

const paneUsage = `usage: sx pane ls [-t tenant] [--json]
       sx pane capture [-t tenant] [-n lines] [--json] pane
       sx pane send [-t tenant] [-e] [-k key]... pane [text...]

Reads and types into the panes of the sx running in the background (the TUI
with its tabs, attached or not), as tmux capture-pane and send-keys do.

  ls                   the panes: ID (tenant/tab.pane), host, state (live,
                       exited, not connected), tab name; * the pane in front
  capture              the text of the pane's screen, without colours
  send                 type text (words joined by spaces), then the keys
  pane                 lab/2.1 (tenant/tab.pane), 2.1 or 2 (the focused
                       pane of tab 2) in the current tenant, or a host shown
                       in exactly one pane (web1, lab/web1)
  -t, --tenant <t>     ls: only this tenant; else the tenant of 2.1 and 2
  -n, --lines <n>      capture: the last n lines of history and screen
  -e, --enter          send: Enter after the text (as -k enter)
  -k, --key <key>      send: a key after the text, again for more: enter,
                       tab, esc, bs, space, up, down, left, right, home, end,
                       pgup, pgdown, delete, C-a … C-z (C-c interrupts)
      --json           ls: [{id, tenant, tab, pane, host, name, state,
                       focused, cols, rows}]; capture: {pane, lines}

Examples:
  sx pane ls
  sx pane capture -n 200 web1
  sx pane send -e lab/2.1 systemctl status nginx
  sx pane send -k C-c 2

Exit: 2 no sx running or no such pane (send also when the pane has exited;
capture gives its last screen); 64 usage error.
`

// keysFlag collects the -k keys in order.
type keysFlag []string

func (k *keysFlag) String() string     { return strings.Join(*k, ",") }
func (k *keysFlag) Set(v string) error { *k = append(*k, v); return nil }

func paneSub(args []string, stdout, stderr io.Writer) int {
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "sx pane: %s\n%s", msg, synopsis(paneUsage))
		return exitUsage
	}
	if len(args) == 0 {
		return usageErr("ls, capture or send is needed")
	}
	op := args[0]
	switch op {
	case "-h", "--help", "-help", "help":
		fmt.Fprint(stdout, paneUsage)
		return 0
	case "list":
		op = "ls"
	case "ls", "capture", "send":
	default:
		return usageErr("unknown command " + op)
	}
	fs := flag.NewFlagSet("sx pane", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var tenant string
	var asJSON, enter bool
	var lines int
	var keys keysFlag
	for _, n := range []string{"t", "tenant"} {
		fs.StringVar(&tenant, n, "", "")
	}
	if op != "send" {
		fs.BoolVar(&asJSON, "json", false, "")
	}
	if op == "capture" {
		for _, n := range []string{"n", "lines"} {
			fs.IntVar(&lines, n, 0, "")
		}
	}
	if op == "send" {
		for _, n := range []string{"e", "enter"} {
			fs.BoolVar(&enter, n, false, "")
		}
		for _, n := range []string{"k", "key"} {
			fs.Var(&keys, n, "")
		}
	}
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			fmt.Fprint(stdout, paneUsage)
			return 0
		}
		return usageErr(flagMsg(err))
	}
	rest := fs.Args()
	switch {
	case op == "ls" && len(rest) > 0:
		return usageErr("unexpected " + rest[0])
	case op != "ls" && len(rest) == 0:
		return usageErr(op + " needs a pane")
	case op == "capture" && len(rest) > 1:
		return usageErr("unexpected " + rest[1])
	case lines < 0:
		return usageErr("-n needs a number from 0")
	}
	if enter {
		keys = append(keys, "enter")
	}
	if err := tui.CheckKeys(keys); err != nil {
		return usageErr(err.Error())
	}
	r := server.Request{Op: op, Tenant: tenant}
	switch op {
	case "ls":
		r.Op = "panes"
	case "capture":
		r.Pane, r.Lines = rest[0], lines
	case "send":
		r.Pane, r.Text, r.Keys = rest[0], strings.Join(rest[1:], " "), keys
		if r.Text == "" && len(r.Keys) == 0 {
			return usageErr("send needs text or a key")
		}
	}
	rep, code := ask(r, stderr)
	if code != 0 {
		return code
	}
	switch op {
	case "ls":
		return printPanes(rep.Panes, asJSON, stdout)
	case "capture":
		if asJSON {
			lines := rep.Lines
			if lines == nil {
				lines = []string{}
			}
			return printJSON(stdout, struct {
				Pane  server.Pane `json:"pane"`
				Lines []string    `json:"lines"`
			}{rep.Panes[0], lines})
		}
		for _, l := range rep.Lines {
			fmt.Fprintln(stdout, l)
		}
	}
	return 0
}

func printPanes(panes []server.Pane, asJSON bool, stdout io.Writer) int {
	if asJSON {
		if panes == nil {
			panes = []server.Pane{}
		}
		return printJSON(stdout, panes)
	}
	var b bytes.Buffer
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  ID\tHOST\tSTATE\tTAB")
	for _, p := range panes {
		mark := " "
		if p.Focused {
			mark = "*"
		}
		fmt.Fprintf(w, "%s %s\t%s\t%s\t%s\n", mark, p.ID, p.Host, p.State, p.Name)
	}
	_ = w.Flush()
	_, _ = stdout.Write(b.Bytes())
	return 0
}

func printJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

// ask sends r to the running sx; a failure is reported on stderr with
// exitNotRun.
func ask(r server.Request, stderr io.Writer) (server.Reply, int) {
	rep, err := server.Ask(server.SocketPath(), r)
	if errors.Is(err, server.ErrNoServer) {
		err = errors.New("no sx running in the background (start sx; detach: false keeps it in front)")
	}
	if err == nil && rep.Error != "" {
		err = errors.New(rep.Error)
	}
	if err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return rep, exitNotRun
	}
	return rep, 0
}
