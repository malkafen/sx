package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/config"
)

// timeoutFlag is a duration given as seconds (30) or with a unit (90s, 5m).
type timeoutFlag time.Duration

func registerTimeout(fs *flag.FlagSet, timeout *timeoutFlag) {
	fs.Var(timeout, "T", "")
	fs.Var(timeout, "timeout", "")
}

func (f *timeoutFlag) String() string { return time.Duration(*f).String() }

func (f *timeoutFlag) Set(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil {
		n, nerr := strconv.ParseUint(v, 10, 32)
		if nerr != nil {
			return err
		}
		d = time.Duration(n) * time.Second
	}
	if d <= 0 {
		return errors.New("must be positive")
	}
	*f = timeoutFlag(d)
	return nil
}

// sizeFlag is a number of bytes, with k or m for KiB or MiB.
type sizeFlag int64

func (f *sizeFlag) String() string { return sizeText(int64(*f)) }

func (f *sizeFlag) Set(v string) error {
	num, mult := strings.ToLower(v), int64(1)
	switch {
	case strings.HasSuffix(num, "k"):
		num, mult = num[:len(num)-1], 1<<10
	case strings.HasSuffix(num, "m"):
		num, mult = num[:len(num)-1], 1<<20
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n <= 0 || n > 1<<40/mult {
		return errors.New("bad size")
	}
	*f = sizeFlag(n * mult)
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

func (o *runOptions) flags() *flag.FlagSet {
	fs := flag.NewFlagSet("sx run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	registerPreset(fs, &o.preset)
	o.registerSelectionFlags(fs)
	fs.Func("script", "", func(v string) error {
		if v != "-" || o.script {
			return errors.New("expected -")
		}
		o.script = true
		return nil
	})
	fs.BoolVar(&o.mode.onlyFailed, "only-failed", false, "")
	fs.BoolVar(&o.mode.summary, "summary", false, "")
	fs.Func("tail", "", func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return errors.New("expected a positive number")
		}
		o.mode.tail = n
		return nil
	})
	registerTenant(fs, &o.tenant)
	o.registerParallel(fs)
	registerTimeout(fs, &o.timeout)
	for _, n := range []string{"M", "max-output"} {
		fs.Var(&o.maxOut, n, "")
	}
	fs.BoolVar(&o.diff, "diff", false, "")
	fs.BoolFunc("dry-run", "", o.setDryRun)
	fs.BoolVar(&o.asJSON, "json", false, "")
	fs.BoolVar(&o.ndjson, "ndjson", false, "")
	return fs
}

func (o *runOptions) setDryRun(v string) error {
	enabled, err := strconv.ParseBool(v)
	if err != nil {
		return err
	}
	if o.dryRunFlags > 0 && o.dryRun != enabled {
		o.conflictingDryRun = true
	}
	o.dryRunFlags++
	o.dryRun = enabled
	return nil
}

func (o *runOptions) registerParallel(fs *flag.FlagSet) {
	for _, n := range []string{"P", "parallel"} {
		fs.IntVar(&o.parallel, n, 10, "")
	}
}

func (o *runOptions) registerHostNames(fs *flag.FlagSet) {
	fs.Func("hosts", "", func(v string) error {
		for _, part := range strings.Split(v, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				return errors.New("empty host")
			}
			o.sel.Hosts = append(o.sel.Hosts, name)
		}
		return nil
	})
}

func (o *runOptions) registerSelectionFlags(fs *flag.FlagSet) {
	o.registerHostNames(fs)
	for _, n := range []string{"g", "groups"} {
		fs.Func(n, "", func(v string) error {
			o.groupLists = append(o.groupLists, v)
			return nil
		})
	}

	for name, dst := range map[string]*[]string{"and": &o.sel.Require, "exclude": &o.sel.Exclude} {
		fs.Func(name, "", func(v string) error {
			gs, err := config.ParseGroups(v)
			if err != nil {
				return err
			}
			if len(gs) == 0 {
				return errors.New("empty group list")
			}
			*dst = append(*dst, gs...)
			return nil
		})
	}
	fs.Func("regex", "", func(v string) error {
		if v == "" || o.sel.Pattern != nil {
			return errors.New("expected one nonempty pattern")
		}
		re, err := regexp.Compile(v)
		if err != nil {
			return err
		}
		re.Longest()
		o.sel.Pattern = re
		return nil
	})
}

var runLongFlags = []string{"only-failed", "summary", "tail", "script", "diff", "dry-run", "json", "ndjson", "tenant", "preset", "groups", "regex", "hosts", "and", "exclude", "parallel", "timeout", "max-output"}
