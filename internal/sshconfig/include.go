package sshconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
	key, raw := splitKV(strings.TrimSpace(line))
	if !strings.EqualFold(key, "include") {
		return line, false
	}
	var args []string
	for _, arg := range configArgs(raw, true) {
		if !isGeneratedPath(arg) {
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

const includeComment = "# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks."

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
	return replaceConfig(cfg, []byte(strings.Join(out, "\n")), perm)
}
