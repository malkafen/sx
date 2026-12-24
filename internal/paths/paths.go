// Package paths resolves sx file locations (XDG layout on Linux and macOS).
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// Home returns the user's home directory.
func Home() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(Home(), fallback)
}

// ConfigRoot is the sx directory under XDG_CONFIG_HOME, or ~/.config/sx.
func ConfigRoot() string { return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "sx") }

// StateRoot is the sx directory under XDG_STATE_HOME, or ~/.local/state/sx.
func StateRoot() string { return filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "sx") }

// RuntimeDir holds askpass sockets, ssh logs and ssh_config snapshots.
func RuntimeDir() string {
	if v := os.Getenv("XDG_RUNTIME_DIR"); v != "" && filepath.IsAbs(v) {
		return filepath.Join(v, "sx")
	}
	return filepath.Join(xdg("XDG_CACHE_HOME", ".cache"), "sx", "run")
}

func GlobalConfig() string        { return filepath.Join(ConfigRoot(), "config.yaml") }
func GeneratedSSHConfig() string  { return filepath.Join(ConfigRoot(), "ssh_config") }
func TenantsDir() string          { return filepath.Join(ConfigRoot(), "tenants") }
func TenantDir(t string) string   { return filepath.Join(TenantsDir(), t) }
func HostsFile(t string) string   { return filepath.Join(TenantDir(t), "hosts.yaml") }
func VaultFile() string           { return filepath.Join(ConfigRoot(), "vault.age") }
func TenantState(t string) string { return filepath.Join(StateRoot(), t) }
func HistoryFile(t string) string { return filepath.Join(TenantState(t), "history.jsonl") }
func UserSSHConfig() string       { return filepath.Join(Home(), ".ssh", "config") }

// ResurrectDir holds the saved tabs and panes (snapshots, lock file).
func ResurrectDir() string { return filepath.Join(StateRoot(), "resurrect") }

// SessionKey encrypts the snapshots; kept apart from them so that a copy of
// the state directory alone cannot be read.
func SessionKey() string { return filepath.Join(ConfigRoot(), "session.key") }

// Tilde shortens a path under $HOME to ~/...
func Tilde(p string) string {
	h := Home()
	if h != "" && strings.HasPrefix(p, h+string(filepath.Separator)) {
		return "~" + p[len(h):]
	}
	return p
}

// Expand expands a leading ~/.
func Expand(p string) string {
	if p == "~" {
		return Home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(Home(), p[2:])
	}
	return p
}
