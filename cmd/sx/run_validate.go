package main

import (
	"flag"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

func (o *runOptions) validate(args []string, fs *flag.FlagSet) string {
	if msg := o.validateArgs(args, fs); msg != "" {
		return msg
	}
	// flag takes the -- that ends its arguments out of rest, so rest is a
	// tail of args and the token before it is that --; a -- left in rest was
	// written after a target or inside the command.
	sep := len(o.rest) < len(args) && args[len(args)-len(o.rest)-1] == "--"
	if msg := o.validateOutput(); msg != "" {
		return msg
	}
	if o.parallel < 1 {
		return "-P needs a number from 1"
	}
	if msg := o.validateGroups(); msg != "" {
		return msg
	}
	return o.validateSelection(sep)
}

func (o *runOptions) validateArgs(args []string, fs *flag.FlagSet) string {
	if o.conflictingDryRun {
		return "conflicting --dry-run values"
	}
	prefix := args[:len(args)-len(o.rest)]
	if msg := o.validateSeparator(fs, prefix); msg != "" {
		return msg
	}
	// flag can consume a standalone --dry-run as another option's value.
	// Only inspect the parsed prefix, leaving SSH and remote arguments alone.
	for _, arg := range prefix {
		name, _, _ := strings.Cut(arg, "=")
		if name == "--dry-run" || name == "-dry-run" {
			o.dryRunFlags--
		}
	}
	if o.dryRunFlags != 0 {
		return "use option=--dry-run for a literal value"
	}
	return ""
}

func (o *runOptions) validateSeparator(fs *flag.FlagSet, prefix []string) string {
	option := separatorOption(fs, prefix)
	if option == "--exclude" {
		return "use --exclude=-- for a literal group"
	}
	if option != "" && (o.sel.Active() || len(o.groupLists) > 0) {
		return "use option=-- for a literal value"
	}
	return ""
}

// flag.Parse has already accepted this prefix. Skip values even when
// they look like options, and distinguish a consumed -- from a separator.
func separatorOption(fs *flag.FlagSet, prefix []string) string {
	var option string
	for i := 0; i < len(prefix)-1; i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(prefix[i], "-"), "=")
		if inline {
			continue
		}
		f := fs.Lookup(name)
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		i++
		if prefix[i] != "--" {
			continue
		}
		if prefix[i-1] == "--exclude" {
			return "--exclude"
		}
		if i == len(prefix)-1 || selectorFlag(name) {
			option = prefix[i-1]
		}
	}
	return option
}

func selectorFlag(name string) bool {
	switch name {
	case "g", "groups", "and", "exclude", "hosts", "regex":
		return true
	}
	return false
}

func (o *runOptions) validateOutput() string {
	if o.asJSON && o.ndjson {
		return "--json or --ndjson, not both"
	}
	if o.mode.summary && o.summaryConflict() {
		return "--summary conflicts with output filters, --diff and --ndjson"
	}
	if o.mode.tail > 0 && o.maxOut > 0 {
		return "choose --tail or -M"
	}
	o.compact = o.mode != (outputMode{})
	if o.compact && o.dryRun {
		return "--dry-run has no results to filter"
	}
	return ""
}

func (o *runOptions) summaryConflict() bool {
	return o.ndjson || o.diff || o.mode.onlyFailed || o.mode.tail > 0 || o.maxOut > 0
}

func (o *runOptions) validateGroups() string {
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
	return o.validateSelectors()
}

func (o *runOptions) validateSelectors() string {
	if len(o.sel.Hosts) > 0 && (len(o.sel.Groups) > 0 || o.sel.Pattern != nil) {
		return "choose --hosts, -g or --regex"
	}
	if len(o.sel.Require)+len(o.sel.Exclude) > 0 && !o.sel.Active() {
		return "--and and --exclude need -g, --hosts or --regex"
	}
	if o.sel.Pattern != nil && len(o.sel.Groups) > 0 {
		return "choose -g or --regex"
	}
	return ""
}

func (o *runOptions) validateSelection(sep bool) string {
	filtered := len(o.sel.Require)+len(o.sel.Exclude) > 0
	if o.script {
		var msg string
		sep, msg = o.scriptCommand(sep)
		if msg != "" {
			return msg
		}
	}
	if (filtered || len(o.sel.Hosts) > 0 || o.sel.Pattern != nil) && !sep {
		return "selection needs -- before the command"
	}
	return o.selectionCommand(sep)
}

func (o *runOptions) scriptCommand(sep bool) (bool, string) {
	selection := o.sel.Active()
	if selection && (sep || len(o.rest) != 0) || !selection && len(o.rest) != 1 {
		return sep, "--script - needs one target or selection and no command"
	}
	if selection {
		o.rest, sep = []string{"sh", "-s"}, true
	} else {
		o.rest = append(o.rest, "--", "sh", "-s")
	}
	return sep, ""
}

func (o *runOptions) selectionCommand(sep bool) string {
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
