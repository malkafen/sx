package sshconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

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

const includeComment = "# Added by sx: hosts from all sx tenants. Must stay above Host/Match blocks."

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
