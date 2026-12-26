package sshconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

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
