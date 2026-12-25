package config

import (
	"fmt"
	"strings"
)

// Preset supplies optional connection settings within one tenant.
type Preset struct {
	User     string `yaml:"user,omitempty"`
	Port     int    `yaml:"port,omitempty"`
	Identity string `yaml:"identity,omitempty"`
	Jump     string `yaml:"jump,omitempty"`
	Direct   bool   `yaml:"direct,omitempty"`
}

// Apply overrides only the fields specified by the preset.
func (p Preset) Apply(h Host) Host {
	if p.User != "" {
		h.User = p.User
	}
	if p.Port != 0 {
		h.Port = p.Port
	}
	if p.Identity != "" {
		h.Identity = p.Identity
	}
	if p.Jump != "" || p.Direct {
		h.Jump, h.Direct = p.Jump, p.Direct
	}
	return h
}

// Settings returns the connection fields of h.
func (h Host) Settings() Preset {
	return Preset{User: h.User, Port: h.Port, Identity: h.Identity, Jump: h.Jump, Direct: h.Direct}
}

// ResolveHost returns inherited settings without modifying the stored host.
// Validate checks references before a tenant is used.
func (f *HostsFile) ResolveHost(h Host) Host {
	base := f.DefaultsFor(h).Apply(h)
	return h.Settings().Apply(f.Presets[h.Preset].Apply(base))
}

// DefaultsFor exempts the tenant's gateway from its own jump setting.
func (f *HostsFile) DefaultsFor(h Host) Preset {
	if h.NoDefaults {
		return Preset{}
	}
	p := f.Defaults
	if p.Jump != "" && p.Jump == h.Name {
		p.Jump, p.Direct = "", true
	}
	return p
}

func (p Preset) validate() error {
	if p.Direct && p.Jump != "" {
		return fmt.Errorf("choose direct or a jump host")
	}
	if p.User != "" && (!safeRe.MatchString(p.User) || strings.HasPrefix(p.User, "-")) {
		return fmt.Errorf("invalid user %q", p.User)
	}
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("invalid port %d", p.Port)
	}
	return ValidateStoredIdentity(p.Identity)
}

// ValidateStoredIdentity checks a key path for the generated ssh_config.
func ValidateStoredIdentity(path string) error {
	if path != "" && !safeRe.MatchString(path) {
		return fmt.Errorf("invalid identity path %q (no spaces or quotes)", path)
	}
	return nil
}

func (f *HostsFile) validatePreset(name string, p Preset) error {
	if err := p.validate(); err != nil {
		return fmt.Errorf("preset %s: %w", name, err)
	}
	if p.Jump != "" && f.Find(p.Jump) == nil {
		return fmt.Errorf("preset %s: jump host %q not found in tenant", name, p.Jump)
	}
	return nil
}

// ValidatePresetName checks a preset name without the @ prefix.
func ValidatePresetName(name string) error {
	if !groupRe.MatchString(name) {
		return fmt.Errorf("invalid preset name %q", name)
	}
	return nil
}
