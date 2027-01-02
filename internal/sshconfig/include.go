package sshconfig

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// IncludeLine is the line added to ~/.ssh/config.
func IncludeLine() string {
	path := paths.Tilde(paths.GeneratedSSHConfig())
	return "Include " + joinArgs([]string{path}, `"`, false)
}

func isOurInclude(line string) bool {
	_, ok := replaceInclude(line, "")
	return ok
}

func isGeneratedPath(path string) bool {
	if strings.HasPrefix(path, "~/") {
		path = paths.Home() + path[1:]
	} else if !filepath.IsAbs(path) {
		path = filepath.Dir(paths.UserSSHConfig()) + "/" + path
	}
	// Cleaning link/.. can change its destination. Compare the directories
	// before cleaning, even if the generated file does not exist yet.
	dir, base := filepath.Split(path)
	if base != filepath.Base(paths.GeneratedSSHConfig()) {
		return false
	}
	if !strings.Contains(dir, "/../") && filepath.Clean(path) == paths.GeneratedSSHConfig() {
		return true
	}
	actual, err := os.Stat(dir)
	if err != nil {
		return false
	}
	expected, err := os.Stat(paths.ConfigRoot())
	return err == nil && os.SameFile(actual, expected)
}

// replaceInclude puts path in place of sx's file in an Include line, or drops
// the file if path is "". ok is false if the line does not include sx's file.
func replaceInclude(line, path string) (out string, ok bool) {
	return rewriteInclude(line, path, isGeneratedPath)
}

func rewriteInclude(line, path string, generated func(string) bool) (out string, ok bool) {
	key, raw := splitKV(strings.TrimSpace(line))
	if !strings.EqualFold(key, "include") {
		return line, false
	}
	var args []string
	for _, arg := range configArgs(raw, true) {
		if !generated(arg) {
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

// HasInclude reports whether ~/.ssh/config includes sx's file for every
// requested alias. Without aliases it checks for an unconditional include.
func HasInclude(aliases ...string) bool {
	return readIncludedConfig(false, aliases...) != nil
}

// HasAnyInclude also counts an Include limited to a Host or Match block.
func HasAnyInclude() bool { return readIncludedConfig(true) != nil }

type includedConfig struct {
	lines     []string
	generated map[string]bool
}

// Keep recognized paths even if a symlink disappears. Recheck other paths
// when writing the snapshot in case a new symlink now leads to sx.
func (c *includedConfig) matches(path string) bool {
	if !c.generated[path] && isGeneratedPath(path) {
		c.generated[path] = true
	}
	return c.generated[path]
}

func readIncludedConfig(conditional bool, aliases ...string) *includedConfig {
	b, err := os.ReadFile(paths.UserSSHConfig())
	if err != nil {
		return nil
	}
	return parseIncludedConfig(b, conditional, aliases...)
}

func parseIncludedConfig(b []byte, conditional bool, aliases ...string) *includedConfig {
	if len(aliases) == 0 {
		aliases = []string{""}
	}
	missing := make(map[string]bool, len(aliases))
	for _, alias := range aliases {
		missing[alias] = true
	}
	cfg := &includedConfig{lines: strings.Split(string(b), "\n"), generated: make(map[string]bool)}
	scope := hostScope{"*"}
	for _, l := range cfg.lines {
		scope = scope.next(l)
		if _, ok := rewriteInclude(l, "", cfg.matches); !ok {
			continue
		}
		for alias := range missing {
			if conditional || scope.matches(alias) {
				delete(missing, alias)
			}
		}
		if len(missing) == 0 {
			return cfg
		}
	}
	return nil
}

type hostScope []string

func (scope hostScope) next(line string) hostScope {
	key, raw := splitKV(strings.TrimSpace(line))
	switch strings.ToLower(key) {
	case "host":
		return configArgs(raw, true)
	case "match":
		args := configArgs(raw, true)
		if len(args) == 1 && strings.EqualFold(args[0], "all") {
			return hostScope{"*"}
		}
		return nil
	}
	return scope
}

func (scope hostScope) matches(alias string) bool {
	matched := false
	for _, pat := range scope {
		pat, exclude := strings.CutPrefix(pat, "!")
		if alias == "" {
			if exclude {
				return false
			}
			matched = matched || pat == "*"
			continue
		}
		// OpenSSH supports * and ? only. Neither [ nor a backslash
		// can occur in an sx alias.
		if strings.ContainsAny(pat, `[\`) {
			continue
		}
		if ok, _ := filepath.Match(pat, alias); ok {
			if exclude {
				return false
			}
			matched = true
		}
	}
	return matched
}

func backupConfig(cfg string, data []byte) (string, error) {
	base := cfg + ".sx-backup-" + time.Now().Format("20060102-150405")
	path := base
	for i := 1; ; i++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			path = base + "-" + strconv.Itoa(i)
			continue
		}
		if err != nil {
			return "", err
		}
		if err := writeBackup(f, data); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
}

func writeBackup(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(f.Name())); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

const includeComment = "# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks."

// Lock the directory because the edit replaces the file and different
// XDG profiles can share the same SSH config.
func includeLock(path string) (*os.File, error) {
	dir, err := os.Open(filepath.Dir(path))
	if os.IsNotExist(err) {
		return nil, &os.PathError{Op: "open", Path: path, Err: unix.ENOENT}
	}
	if err != nil {
		return nil, err
	}
	return lockDirectory(context.Background(), dir, unix.LOCK_EX, "~/.ssh/config")
}

// AddInclude prepends an unconditional Include if absent and returns the
// backup path, or "" if no file existed or no change was needed.
func AddInclude() (string, error) {
	cfg := paths.UserSSHConfig()
	if err := fsutil.EnsureDir(filepath.Dir(cfg)); err != nil {
		return "", err
	}
	lock, err := includeLock(cfg)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	old, err := os.ReadFile(cfg)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	perm := os.FileMode(0o600)
	backup := ""
	if err == nil {
		if parseIncludedConfig(old, false) != nil {
			return "", nil
		}
		if st, e := os.Stat(cfg); e == nil {
			perm = st.Mode().Perm() &^ 0o077
		}
		backup, err = backupConfig(cfg, old)
		if err != nil {
			return "", err
		}
	}
	var b bytes.Buffer
	b.WriteString(includeComment + "\n")
	b.WriteString(IncludeLine() + "\n\n")
	b.Write(old)
	return backup, replaceConfig(cfg, b.Bytes(), perm)
}

func replaceConfig(path string, data []byte, perm os.FileMode) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		// A dangling symlink also yields ENOENT. Only create a missing entry.
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			return err
		}
		target = path
	}
	return fsutil.Replace(target, data, perm)
}

// RemoveInclude removes sx's Include line and its comment.
func RemoveInclude() error {
	cfg := paths.UserSSHConfig()
	lock, err := includeLock(cfg)
	if err != nil {
		return err
	}
	defer lock.Close()
	old, err := os.ReadFile(cfg)
	if err != nil {
		return err
	}
	perm := os.FileMode(0o600)
	if st, err := os.Stat(cfg); err == nil {
		perm = st.Mode().Perm() &^ 0o077
	}
	out := withoutIncludes(strings.Split(string(old), "\n"))
	return replaceConfig(cfg, []byte(strings.Join(out, "\n")), perm)
}

func withoutIncludes(lines []string) []string {
	var out []string
	scope := hostScope{"*"}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		scope = scope.next(l)
		if !scope.matches("") {
			out = append(out, l)
			continue
		}
		if strings.TrimRight(l, " \t\r") == includeComment && i+1 < len(lines) && isOurInclude(lines[i+1]) {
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
	return out
}
