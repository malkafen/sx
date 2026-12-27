package sshconfig

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// SystemConfig is OpenSSH's system-wide configuration; replaced in tests.
var SystemConfig = "/etc/ssh/ssh_config"

// ExplicitConfig writes a private configuration for connecting to literal
// addresses: the one ssh would use, but without the aliases equal to
// them or the password-only default on the qualified aliases in keyHops.
// The caller calls remove when ssh has exited.
func ExplicitConfig(ctx context.Context, addresses []string, keyHops ...string) (path string, remove func(), err error) {
	return explicitConfig(ctx, addresses, readIncludedConfig(false), keyHops)
}

// ExplicitUserConfig applies literal addresses and jump overrides when using the user's SSH config.
func ExplicitUserConfig(ctx context.Context, addresses []string, keyHops ...string) (path string, remove func(), err error) {
	userConfig := readIncludedConfig(true)
	if userConfig == nil {
		return "", nil, nil
	}
	return explicitConfig(ctx, addresses, userConfig, keyHops)
}

func explicitConfig(ctx context.Context, addresses []string, userConfig *includedConfig, keyHops []string) (path string, remove func(), err error) {
	all := map[string]*config.HostsFile{}
	if err := syncHosts(ctx, all, ""); err != nil && !errors.Is(err, ErrBrokenTenants) {
		return "", nil, err
	}
	names := filteredAliases(all, addresses)
	return privateConfig(jumpConfig(all, names, keyHops), userConfig)
}

func filteredAliases(all map[string]*config.HostsFile, addresses []string) aliasSet {
	names := hostAliases(all)
	for _, a := range addresses {
		delete(names.short, a)
		delete(names.qualified, a)
		// With CanonicalizeHostname or Match final ssh matches again in lower case.
		delete(names.short, strings.ToLower(a))
		delete(names.qualified, strings.ToLower(a))
	}
	return names
}

// Snapshot writes the selected tenant's loaded hosts and the other tenants'
// aliases to a private configuration, omitting aliases that match
// literal addresses. Call remove after the last ssh exits.
func Snapshot(t string, f *config.HostsFile, aliases ...string) (path string, remove func(), err error) {
	return SessionConfig(context.Background(), map[string]*config.HostsFile{t: f}, nil, nil, aliases)
}

// SessionConfig snapshots inventory and jump overrides for a single connection.
// The caller supplies a fresh map containing the inventories used to resolve the route.
func SessionConfig(ctx context.Context, all map[string]*config.HostsFile, addresses, keyHops, aliases []string) (path string, remove func(), err error) {
	if len(addresses) != 0 || len(keyHops) != 0 {
		current := map[string]*config.HostsFile{}
		if err := syncHosts(ctx, current, ""); err != nil && !errors.Is(err, ErrBrokenTenants) {
			return "", nil, err
		}
		// Shared aliases must stay current. Only the private copy uses the prepared hops.
		maps.Copy(current, all)
		all = current
	} else {
		loadAll(all, "", nil)
	}
	names := filteredAliases(all, addresses)
	return privateConfig(jumpConfig(all, names, keyHops), readIncludedConfig(false, aliases...))
}

func privateConfig(aliases []byte, userConfig *includedConfig) (path string, remove func(), err error) {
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
	if path, err = writePrivate(dir, aliases, userConfig); err != nil {
		remove()
		return "", nil, err
	}
	return path, remove, nil
}

func writePrivate(dir string, aliases []byte, userConfig *includedConfig) (string, error) {
	generated := filepath.Join(dir, "aliases")
	if err := os.WriteFile(generated, aliases, 0o600); err != nil {
		return "", err
	}
	if userConfig == nil {
		return generated, nil
	}
	lines := userConfig.lines
	for i, l := range lines {
		lines[i], _ = rewriteInclude(l, generated, userConfig.matches)
	}
	// ssh -F skips the system-wide file. Host * ends the last block of the user's file.
	lines = append(lines, "Host *", "Include "+q(SystemConfig), "")
	path := filepath.Join(dir, "config")
	return path, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
}

var literalLogin = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ProxyJump starts a separate ssh with the same -F. Match only the
// overridden login when it can be expressed as a literal SSH pattern.
func jumpConfig(all map[string]*config.HostsFile, names aliasSet, hops []string) []byte {
	aliases := generate(all, names)
	if len(hops) == 0 {
		return aliases
	}
	var b bytes.Buffer
	for _, hop := range hops {
		user, alias, ok := strings.Cut(hop, "@")
		if !ok {
			alias = hop
		}
		h, usesPassword := passwordJump(all, alias)
		if !usesPassword {
			continue
		}
		// Match user defaults to the local login until User is set.
		if h.User != "" {
			b.WriteString("Host " + alias + "\n  User " + h.User + "\n")
		}
		b.WriteString("Match originalhost " + alias)
		if ok && literalLogin.MatchString(user) {
			b.WriteString(" user " + user)
		}
		b.WriteString("\n  PreferredAuthentications publickey,keyboard-interactive,password\n")
	}
	b.Write(aliases)
	return b.Bytes()
}

func passwordJump(all map[string]*config.HostsFile, alias string) (config.Host, bool) {
	tenant, name, _ := strings.Cut(strings.TrimPrefix(alias, "_"), ".")
	f := all[tenant]
	if f == nil {
		return config.Host{}, false
	}
	raw := f.Find(name)
	if raw == nil {
		return config.Host{}, false
	}
	h := f.ResolveHost(*raw)
	_, explicit := h.Options["PreferredAuthentications"]
	return h, h.IsPassword() && !explicit
}
