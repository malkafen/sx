package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// ImportResult summarizes an ssh_config import.
type ImportResult struct {
	Added    []string
	Skipped  []Skip
	Warnings []string
}

// Skip is a host that was not imported and why.
type Skip struct{ Name, Reason string }

// ImportSSHConfig imports concrete Host blocks of an ssh_config file into
// tenant t. Hosts whose name already exists are skipped.
func ImportSSHConfig(t, file string) (*ImportResult, error) {
	if file == "" {
		file = paths.UserSSHConfig()
	}
	r, err := os.Open(paths.Expand(file))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	imported, warns := sshconfig.Parse(r)
	res := &ImportResult{Warnings: warns}
	err = editHosts(t, func(f *config.HostsFile) error {
		candidates := *f
		candidates.Hosts = slices.Clone(f.Hosts)
		reasons := make([]string, len(imported))
		for i, im := range imported {
			res.Warnings = append(res.Warnings, im.Warnings...)
			if candidates.Find(im.Host.Name) != nil {
				reasons[i] = "name exists"
			} else if err := im.Host.Validate(); err != nil {
				reasons[i] = err.Error()
			} else {
				candidates.Hosts = append(candidates.Hosts, im.Host)
			}
		}
		for i, im := range imported {
			if reasons[i] != "" {
				res.Skipped = append(res.Skipped, Skip{im.Host.Name, reasons[i]})
				continue
			}
			if _, err := candidates.Chain(im.Host.Name); err != nil {
				res.Skipped = append(res.Skipped, Skip{im.Host.Name, err.Error()})
				continue
			}
			f.Hosts = append(f.Hosts, im.Host)
			res.Added = append(res.Added, im.Host.Name)
		}
		if len(res.Added) == 0 {
			return errNoChange
		}
		return nil
	})
	return res, err
}

// HasInclude reports whether ~/.ssh/config includes sx's ssh_config.
func HasInclude() bool { return sshconfig.HasInclude() }

// AddInclude adds the Include line; returns the backup path.
func AddInclude() (string, error) {
	if err := sshconfig.Regenerate(); err != nil {
		return "", err
	}
	return sshconfig.AddInclude()
}

// RemoveInclude removes the Include line.
func RemoveInclude() error { return sshconfig.RemoveInclude() }

// IncludeLine is the line AddInclude adds.
func IncludeLine() string { return sshconfig.IncludeLine() }

// Check is one diagnostic result.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

var sshVerRe = regexp.MustCompile(`OpenSSH_(\d+)\.(\d+)`)

// Doctor checks the environment.
func Doctor() []Check {
	var out []Check
	add := func(name string, ok bool, detail string) { out = append(out, Check{name, ok, detail}) }

	v, err := runner.SSHVersion()
	switch m := sshVerRe.FindStringSubmatch(v); {
	case err != nil:
		add("ssh", false, "ssh not found: "+err.Error())
	case m == nil:
		add("ssh", false, "unknown ssh version: "+v)
	default:
		maj, _ := strconv.Atoi(m[1])
		min, _ := strconv.Atoi(m[2])
		ok := maj > 8 || (maj == 8 && min >= 4)
		d := v
		if !ok {
			d += " (8.4+ needed for stored passwords)"
		}
		add("ssh", ok, d)
	}

	if HasInclude() {
		add("include", true, "~/.ssh/config includes "+paths.Tilde(paths.GeneratedSSHConfig()))
	} else {
		add("include", false, "~/.ssh/config does not include sx hosts (ctrl+x); sx uses ssh -F")
	}

	if err := sshconfig.Regenerate(); err != nil {
		add("ssh_config", false, err.Error())
	} else {
		add("ssh_config", true, paths.Tilde(paths.GeneratedSSHConfig()))
	}

	var bad []string
	for _, p := range []string{paths.ConfigRoot(), paths.GeneratedSSHConfig(), paths.GlobalConfig(), paths.VaultFile()} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if err := fsutil.CheckPerm(p); err != nil {
			bad = append(bad, err.Error())
		}
	}
	for _, t := range config.Tenants() {
		for _, p := range []string{paths.TenantDir(t), paths.HostsFile(t)} {
			if _, err := os.Stat(p); err != nil {
				continue
			}
			if err := fsutil.CheckPerm(p); err != nil {
				bad = append(bad, err.Error())
			}
		}
	}
	if len(bad) > 0 {
		add("permissions", false, strings.Join(bad, "; "))
	} else {
		add("permissions", true, "no group/other access")
	}

	if self, err := os.Executable(); err == nil {
		self, _ = filepath.EvalSymlinks(self)
		if w := writableBy(self); w != "" {
			add("binary", false, fmt.Sprintf("%s is %s; a replaced sx would see master passwords", self, w))
		} else {
			add("binary", true, self)
		}
	}
	return out
}

// writableBy describes who other than root may replace path ("" if nobody).
func writableBy(path string) string {
	for p := path; ; p = filepath.Dir(p) {
		st, err := os.Stat(p)
		if err == nil {
			if st.Mode().Perm()&0o022 != 0 && st.Mode()&os.ModeSticky == 0 {
				return "writable by group/others (" + p + ")"
			}
			if owner(st) == os.Getuid() && os.Getuid() != 0 {
				return "owned by you (" + p + "); install as root to protect it"
			}
		}
		if p == filepath.Dir(p) {
			return ""
		}
	}
}
