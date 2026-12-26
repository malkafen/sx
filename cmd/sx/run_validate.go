package main

import (
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

func (o *runOptions) validate(args []string) string {
	if o.conflictingDryRun {
		return "conflicting --dry-run values"
	}
	for i := range len(args) - 1 {
		if args[i] == "--exclude" && args[i+1] == "--" {
			return "use --exclude=-- for a literal group"
		}
	}
	// flag can consume a standalone --dry-run as another option's value.
	// Only inspect the parsed prefix, leaving SSH and remote arguments alone.
	for _, arg := range args[:len(args)-len(o.rest)] {
		name, _, _ := strings.Cut(arg, "=")
		if name == "--dry-run" || name == "-dry-run" {
			o.dryRunFlags--
		}
	}
	if o.dryRunFlags != 0 {
		return "use option=--dry-run for a literal value"
	}
	// flag takes the -- that ends its arguments out of rest, so rest is a
	// tail of args and the token before it is that --; a -- left in rest was
	// written after a target or inside the command.
	sep := len(o.rest) < len(args) && args[len(args)-len(o.rest)-1] == "--"
	if o.asJSON && o.ndjson {
		return "--json or --ndjson, not both"
	}
	if o.mode.summary && (o.ndjson || o.diff || o.mode.onlyFailed || o.mode.tail > 0 || o.maxOut > 0) {
		return "--summary conflicts with output filters, --diff and --ndjson"
	}
	if o.mode.tail > 0 && o.maxOut > 0 {
		return "choose --tail or -M"
	}
	o.compact = o.mode != (outputMode{})
	if o.compact && o.dryRun {
		return "--dry-run has no results to filter"
	}
	if o.parallel < 1 {
		return "-P needs a number from 1"
	}
	for _, list := range o.groupLists {
		gs, err := config.ParseGroups(list)
		if err != nil {
			return err.Error()
		}
		if len(gs) == 0 {
			return "-g needs a group name"
		}
		o.sel.Groups = gs
	}
	if len(o.groupLists) > 1 {
		return "repeated -g: use one comma-separated list"
	}
	if len(o.sel.Hosts) > 0 && (len(o.sel.Groups) > 0 || o.sel.Pattern != nil) {
		return "choose --hosts, -g or --regex"
	}
	if o.sel.Pattern != nil && len(o.sel.Groups) > 0 {
		return "choose -g or --regex"
	}
	filtered := len(o.sel.Require)+len(o.sel.Exclude) > 0
	if filtered && !o.sel.Active() {
		return "--and and --exclude need -g, --hosts or --regex"
	}
	return o.validateSelection(sep, filtered)
}

func (o *runOptions) validateSelection(sep, filtered bool) string {
	if o.script {
		selection := o.sel.Active()
		if selection && (sep || len(o.rest) != 0) || !selection && len(o.rest) != 1 {
			return "--script - needs one target or selection and no command"
		}
		if selection {
			o.rest, sep = []string{"sh", "-s"}, true
		} else {
			o.rest = append(o.rest, "--", "sh", "-s")
		}
	}
	if (filtered || len(o.sel.Hosts) > 0 || o.sel.Pattern != nil) && !sep {
		return "selection needs -- before the command"
	}
	if o.diff && !o.sel.Active() {
		return "--diff needs -g, --hosts or --regex"
	}
	if o.diff && (o.dryRun || o.ndjson) {
		return "--diff conflicts with --dry-run and --ndjson"
	}
	if o.sel.Active() {
		if !sep && slices.Contains(o.rest, "--") {
			return "-g goes without a target"
		}
		o.command = o.rest
	}
	return ""
}

func (o *runOptions) commandError() string {
	remote := o.command
	// A second -- alone is still a missing command, but belongs to ssh otherwise.
	if o.sel.Active() && len(remote) > 0 && remote[0] == "--" {
		remote = remote[1:]
	}
	if len(remote) == 0 {
		return "a command is needed after --"
	}
	if blankCommand(remote) {
		return "the command is empty"
	}
	for _, a := range remote {
		name, _, _ := strings.Cut(a, "=")
		switch name {
		case "--json", "--ndjson", "--dry-run":
			return a + " goes before --"
		}
	}
	return ""
}
