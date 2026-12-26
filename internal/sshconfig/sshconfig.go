// Package sshconfig generates sx's ssh_config, manages the Include line in
// ~/.ssh/config and imports existing ssh_config files.
package sshconfig

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// ErrBrokenTenants reports that the generated config omits unreadable tenants.
var ErrBrokenTenants = errors.New("ssh_config generated without broken tenants")

func loadAll(all map[string]*config.HostsFile, except string) []error {
	var errs []error
	for _, t := range config.Tenants() {
		if t == except {
			continue
		}
		f, err := config.LoadHosts(t)
		if err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", t, err))
			continue
		}
		all[t] = f
	}
	return errs
}

// Regenerate writes the generated ssh_config from all tenants.
func Regenerate() error {
	all := map[string]*config.HostsFile{}
	errs := loadAll(all, "")
	if err := fsutil.WriteAtomic(paths.GeneratedSSHConfig(), Generate(all), 0o600); err != nil {
		return err
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrBrokenTenants, errs)
	}
	return nil
}

// Sync rewrites ssh_config when it no longer matches hosts.yaml, e.g. after a
// hand edit. Broken tenants are omitted and reported as ErrBrokenTenants.
func Sync() error {
	return SyncWithout("")
}

// SyncWithout refreshes aliases after tenant t failed to load, without retrying it.
func SyncWithout(t string) error {
	return syncHosts(map[string]*config.HostsFile{}, t)
}

// SyncTenant refreshes the aliases and returns the same inventory used for t.
// If t fails to load, it refreshes the other aliases and returns t's load error.
func SyncTenant(t string) (*config.HostsFile, error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		_ = SyncWithout(t)
		return nil, err
	}
	all := map[string]*config.HostsFile{}
	if len(f.Hosts) > 0 || config.TenantExists(t) {
		all[t] = f
	}
	if err := syncHosts(all, t); err != nil && !errors.Is(err, ErrBrokenTenants) {
		return nil, err
	}
	return f, nil
}

func syncHosts(all map[string]*config.HostsFile, except string) error {
	errs := loadAll(all, except)
	old, err := os.ReadFile(paths.GeneratedSSHConfig())
	data := Generate(all)
	if err != nil || !bytes.Equal(old, data) {
		if err := fsutil.WriteAtomic(paths.GeneratedSSHConfig(), data, 0o600); err != nil {
			return err
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrBrokenTenants, errs)
	}
	return nil
}

// SystemConfig is OpenSSH's system-wide configuration; replaced in tests.
var SystemConfig = "/etc/ssh/ssh_config"

// ExplicitConfig writes a private configuration for connecting to literal
// addresses: the one ssh would use, but without the short aliases equal to
// them. The caller calls remove when ssh has exited. The path is "" when no
// address matches a short alias, so the usual configuration is safe.
func ExplicitConfig(addresses []string) (path string, remove func(), err error) {
	all := map[string]*config.HostsFile{}
	if err := syncHosts(all, ""); err != nil && !errors.Is(err, ErrBrokenTenants) {
		return "", nil, err
	}
	short := shortAliases(all)
	n := len(short)
	for _, a := range addresses {
		delete(short, a)
		// With CanonicalizeHostname or Match final ssh matches again in lower case.
		delete(short, strings.ToLower(a))
	}
	if len(short) == n {
		return "", nil, nil
	}
	return privateConfig(generate(all, short))
}

// Snapshot writes the selected tenant's loaded hosts and the other tenants'
// aliases to a private configuration. Call remove after the last ssh exits.
func Snapshot(t string, f *config.HostsFile) (path string, remove func(), err error) {
	all := map[string]*config.HostsFile{t: f}
	loadAll(all, t)
	return privateConfig(Generate(all))
}

func privateConfig(aliases []byte) (path string, remove func(), err error) {
	root := paths.RuntimeDir()
	// ProxyJump passes -F to a shell without quoting the path.
	if strings.Trim(root, "/-._abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
		root = "/tmp"
	} else if err := fsutil.EnsureDir(root); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(root, "ssh-config-")
	if err != nil {
		return "", nil, err
	}
	remove = func() { os.RemoveAll(dir) }
	if path, err = writePrivate(dir, aliases); err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

func writePrivate(dir string, aliases []byte) (string, error) {
	generated := filepath.Join(dir, "aliases")
	if err := os.WriteFile(generated, aliases, 0o600); err != nil {
		return "", err
	}
	if !HasInclude() {
		return generated, nil
	}
	user, err := os.ReadFile(paths.UserSSHConfig())
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(user), "\n")
	for i, l := range lines {
		lines[i], _ = replaceInclude(l, generated)
	}
	// ssh -F skips the system-wide file. Host * ends the last block of the user's file.
	lines = append(lines, "Host *", "Include "+q(SystemConfig), "")
	path := filepath.Join(dir, "config")
	return path, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
}

// IncludeLine is the line added to ~/.ssh/config.
func IncludeLine() string { return "Include " + paths.Tilde(paths.GeneratedSSHConfig()) }

func isOurInclude(line string) bool {
	_, ok := replaceInclude(line, "")
	return ok
}

// replaceInclude puts path in place of sx's file in an Include line, or drops
// the file if path is "". ok is false if the line does not include sx's file.
func replaceInclude(line, path string) (out string, ok bool) {
	key, raw := splitKV(strings.TrimSpace(line))
	if !strings.EqualFold(key, "include") {
		return line, false
	}
	var args []string
	for _, arg := range configArgs(raw, true) {
		if paths.Expand(arg) != paths.GeneratedSSHConfig() {
			args = append(args, arg)
			continue
		}
		ok = true
		if path != "" {
			args = append(args, path)
		}
	}
	if !ok {
		return line, false
	}
	if len(args) == 0 {
		return "", true
	}
	return "Include " + joinArgs(args, `"`, false), true
}

// HasInclude reports whether ~/.ssh/config includes sx's file.
func HasInclude() bool {
	b, err := os.ReadFile(paths.UserSSHConfig())
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if isOurInclude(l) {
			return true
		}
	}
	return false
}

// AddInclude prepends the Include line, backing up the existing file.
// Returns the backup path ("" if there was no file).
func AddInclude() (string, error) {
	cfg := paths.UserSSHConfig()
	if err := fsutil.EnsureDir(filepath.Dir(cfg)); err != nil {
		return "", err
	}
	old, err := os.ReadFile(cfg)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	perm := os.FileMode(0o600)
	backup := ""
	if err == nil {
		if st, e := os.Stat(cfg); e == nil {
			perm = st.Mode().Perm() &^ 0o077
		}
		backup = cfg + ".sx-backup-" + time.Now().Format("20060102-150405")
		if err := fsutil.WriteAtomic(backup, old, 0o600); err != nil {
			return "", err
		}
	}
	var b bytes.Buffer
	b.WriteString("# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks.\n")
	b.WriteString(IncludeLine() + "\n\n")
	b.Write(old)
	return backup, fsutil.Replace(resolved(cfg), b.Bytes(), perm)
}

// resolved follows a symlinked ~/.ssh/config (e.g. into a dotfiles repo), so
// that the file it points to is updated and the link stays.
func resolved(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

// RemoveInclude removes sx's Include line and its comment.
func RemoveInclude() error {
	cfg := paths.UserSSHConfig()
	old, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	perm := os.FileMode(0o600)
	if st, err := os.Stat(cfg); err == nil {
		perm = st.Mode().Perm() &^ 0o077
	}
	var out []string
	lines := strings.Split(string(old), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "# Added by sx:") {
			continue
		}
		if rest, ok := replaceInclude(l, ""); ok {
			if rest != "" {
				out = append(out, rest)
				continue
			}
			if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "" {
				i++
			}
			continue
		}
		out = append(out, l)
	}
	return fsutil.Replace(resolved(cfg), []byte(strings.Join(out, "\n")), perm)
}

// Imported is a host parsed from an ssh_config file.
type Imported struct {
	Host     config.Host
	Warnings []string
}

// Parse reads concrete Host blocks (no wildcards) from an ssh_config.
// Match blocks, Include and command-executing options are skipped with a warning.
func Parse(r io.Reader) ([]Imported, []string) {
	var out []Imported
	var global []string
	var cur []int
	seen := make(map[string]bool)
	inMatch := false
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxLine)
	ln := 0
	for sc.Scan() {
		ln++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw := splitKV(line)
		args := configArgs(raw, true)
		lk := strings.ToLower(key)
		switch lk {
		case "host":
			inMatch = false
			clear(seen)
			cur = nil
			for _, pat := range args {
				if strings.ContainsAny(pat, "*?!") {
					continue
				}
				out = append(out, Imported{Host: config.Host{Name: pat, Host: pat}})
				cur = append(cur, len(out)-1)
			}
			continue
		case "match":
			inMatch = true
			cur = nil
			global = append(global, fmt.Sprintf("line %d: Match block skipped", ln))
			continue
		case "include":
			global = append(global, fmt.Sprintf("line %d: Include %s not followed", ln, strings.Join(args, " ")))
			continue
		}
		if inMatch || len(cur) == 0 {
			continue
		}
		switch lk {
		case "hostname", "user", "port":
			if seen[lk] {
				continue
			}
			seen[lk] = true
		}
		val := strings.Join(args, " ")
		for _, idx := range cur {
			im := &out[idx]
			h := &im.Host
			switch lk {
			case "hostname":
				h.Host = val
			case "user":
				h.User = val
			case "port":
				if p, err := strconv.Atoi(val); err == nil {
					h.Port = p
				}
			case "identityfile":
				if h.Identity == "" {
					h.Identity = val
				} else {
					im.Warnings = append(im.Warnings, "extra IdentityFile "+val+" ignored")
				}
			case "proxyjump":
				if h.Jump == "" && !h.Direct {
					if strings.EqualFold(val, "none") {
						h.Direct = true
					} else {
						h.Jump = val
					}
				}
			default:
				c, ok := config.CanonicalOption(key)
				if !ok {
					im.Warnings = append(im.Warnings, "option "+key+" skipped")
					continue
				}
				if h.Options == nil {
					h.Options = map[string]string{}
				}
				if _, set := h.Options[c]; !set { // first value wins, like ssh
					if argumentList(c) {
						// An unquoted list of relative paths looks like one path with spaces in YAML.
						quoteAll := c == "UserKnownHostsFile" && len(args) > 1 && !rootedPaths(args)
						h.Options[c] = joinArgs(args, "'", quoteAll)
					} else {
						h.Options[c] = val
					}
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		global = append(global, fmt.Sprintf("line %d: %v; the rest of the file was not read", ln+1, err))
	}
	return out, global
}

// maxLine is the longest ssh_config line Parse reads.
const maxLine = 1 << 20
