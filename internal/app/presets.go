package app

import (
	"fmt"
	"os"
	"strconv"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func (a *adhoc) rawHost() config.Host {
	h := config.Host{Host: a.host, Port: a.port, User: a.user,
		Jump: a.jump, Preset: a.preset, Direct: a.direct || a.foreignJmp != ""}
	if n := len(a.identities); n > 0 {
		h.Identity = a.identities[n-1]
	}
	return h
}

// Both ssh and scp accept -o, but their port and login flags differ.
func connectionOptions(t string, p config.Preset) []string {
	var opts []string
	if p.User != "" {
		opts = append(opts, "-o", "User="+p.User)
	}
	if p.Port != 0 {
		opts = append(opts, "-o", "Port="+strconv.Itoa(p.Port))
	}
	if p.Identity != "" {
		opts = append(opts, "-o", "IdentityFile="+p.Identity, "-o", "IdentitiesOnly=yes")
	}
	if p.Jump != "" {
		opts = append(opts, "-o", "ProxyJump="+config.Alias(t, p.Jump))
	} else if p.Direct {
		opts = append(opts, "-o", "ProxyJump=none")
	}
	return opts
}

// Do not repeat a value already supplied on the SSH command line.
func (a *adhoc) missing(p config.Preset) config.Preset {
	if a.user != "" {
		p.User = ""
	}
	if a.port != 0 {
		p.Port = 0
	}
	if len(a.identities) > 0 {
		p.Identity = ""
	}
	if a.jump != "" || a.direct || a.foreignJmp != "" {
		p.Jump, p.Direct = "", false
	}
	return p
}

func samePreset(name string, before, after *config.HostsFile) bool {
	if name == "" {
		return before.Defaults == after.Defaults
	}
	a, had := before.Presets[name]
	b, has := after.Presets[name]
	return had == has && a == b
}

// SettingsSnapshot records whether a settings form started without hosts.yaml.
type SettingsSnapshot struct {
	*config.HostsFile
	missing bool
}

// LoadSettings reads a tenant's inventory or starts with empty settings if
// the tenant exists but has no hosts.yaml.
func LoadSettings(t string) (*SettingsSnapshot, error) {
	f, err := config.LoadExistingHosts(t)
	if err == nil {
		return &SettingsSnapshot{HostsFile: f}, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if _, statErr := os.Lstat(paths.HostsFile(t)); !os.IsNotExist(statErr) || !TenantExists(t) {
		return nil, fmt.Errorf("inventory unavailable, check the tenant")
	}
	return &SettingsSnapshot{HostsFile: &config.HostsFile{Version: 1}, missing: true}, nil
}

// LoadListSettings opens connection settings for the displayed tenant.
// A previously loaded inventory must still exist.
func LoadListSettings(t string, displayed *config.HostsFile) (*SettingsSnapshot, error) {
	cfg, err := LoadSettings(t)
	if err == nil && displayed != nil && cfg.missing {
		return nil, fmt.Errorf("inventory removed, restore hosts.yaml")
	}
	return cfg, err
}

// SavePresetIfUnchanged is like SavePreset but checks the selected settings
// against the inventory shown to the user when original is non-nil.
func SavePresetIfUnchanged(t, name string, p *config.Preset, original *SettingsSnapshot) error {
	if original == nil {
		return editHosts(t, func(f *config.HostsFile) error { return setPreset(f, name, p) })
	}
	return locked(func() error {
		current, err := LoadSettings(t)
		if err != nil {
			return err
		}
		if current.missing && !original.missing {
			return fmt.Errorf("inventory removed, reopen the menu")
		}
		if !samePreset(name, original.HostsFile, current.HostsFile) {
			return fmt.Errorf("connection settings changed, reopen the form")
		}
		if err := setPreset(current.HostsFile, name, p); err != nil {
			return err
		}
		return saveHosts(t, current.HostsFile)
	})
}

func setPreset(f *config.HostsFile, name string, p *config.Preset) error {
	switch {
	case p == nil:
		for _, h := range f.Hosts {
			if h.Preset == name {
				return fmt.Errorf("preset %s is used by %s", name, h.Name)
			}
		}
		delete(f.Presets, name)
	case name == "":
		f.Defaults = *p
	default:
		if f.Presets == nil {
			f.Presets = make(map[string]config.Preset)
		}
		f.Presets[name] = *p
	}
	return nil
}
