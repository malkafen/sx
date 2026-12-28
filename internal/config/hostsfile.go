package config

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// HostsFile is tenants/<t>/hosts.yaml.
type HostsFile struct {
	Version  int               `yaml:"version"`
	Defaults Preset            `yaml:"defaults,omitempty"`
	Presets  map[string]Preset `yaml:"presets,omitempty"`
	Policy   *Policy           `yaml:"policy,omitempty"`
	Hosts    []Host            `yaml:"hosts"`
}

// Validate checks all hosts, uniqueness and jump references.
func (f *HostsFile) Validate() error {
	if err := f.validatePresets(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		if err := f.validateHost(h); err != nil {
			return err
		}
		if seen[h.Name] {
			return fmt.Errorf("duplicate host %q", h.Name)
		}
		seen[h.Name] = true
	}
	for i := range f.Hosts {
		if _, err := f.Chain(f.Hosts[i].Name); err != nil {
			return err
		}
	}
	return f.validatePolicy()
}

func (f *HostsFile) validatePresets() error {
	if err := f.validatePreset("defaults", f.Defaults); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(f.Presets)) {
		p := f.Presets[name]
		if err := ValidatePresetName(name); err != nil {
			return err
		}
		if err := f.validatePreset(name, p); err != nil {
			return err
		}
	}
	return nil
}

func (f *HostsFile) validateHost(h *Host) error {
	if name := h.Preset; name != "" {
		if _, ok := f.Presets[name]; !ok {
			return fmt.Errorf("host %s: unknown preset %q", h.Name, name)
		}
	}
	return h.Validate()
}

// Find returns a host by name.
func (f *HostsFile) Find(name string) *Host {
	for i := range f.Hosts {
		if f.Hosts[i].Name == name {
			return &f.Hosts[i]
		}
	}
	return nil
}

// Chain returns the host followed by its jump hosts.
func (f *HostsFile) Chain(name string) ([]*Host, error) {
	var out []*Host
	seen := map[string]bool{}
	for cur := name; cur != ""; {
		if seen[cur] {
			return nil, fmt.Errorf("host %s: jump loop via %s", name, cur)
		}
		seen[cur] = true
		h := f.Find(cur)
		if h == nil {
			if cur == name {
				return nil, fmt.Errorf("host %q: %w", name, ErrNotFound)
			}
			return nil, fmt.Errorf("host %s: jump host %q not found in tenant", name, cur)
		}
		resolved := f.ResolveHost(*h)
		out = append(out, &resolved)
		cur = resolved.Jump
	}
	return out, nil
}

// Upsert adds or replaces a host.
func (f *HostsFile) Upsert(h Host) {
	if p := f.Find(h.Name); p != nil {
		*p = h
		return
	}
	f.Hosts = append(f.Hosts, h)
}

// Remove deletes a host and its policy rule; returns false if absent.
func (f *HostsFile) Remove(name string) bool {
	for i := range f.Hosts {
		if f.Hosts[i].Name == name {
			f.Hosts = append(f.Hosts[:i], f.Hosts[i+1:]...)
			if f.Policy != nil {
				delete(f.Policy.Hosts, name)
			}
			return true
		}
	}
	return false
}

// Replace stores h in place of the host called old (h may carry a new name)
// and points hosts that jumped via old and its policy rule at the new name.
func (f *HostsFile) Replace(old string, h Host) error {
	p := f.Find(old)
	if p == nil {
		return fmt.Errorf("host %q: %w", old, ErrNotFound)
	}
	if h.Name != old {
		if f.Find(h.Name) != nil {
			return fmt.Errorf("host %q already exists", h.Name)
		}
		f.renameReferences(old, &h)
	}
	*p = h
	return nil
}

func (f *HostsFile) renameReferences(old string, h *Host) {
	for i := range f.Hosts {
		if f.Hosts[i].Jump == old {
			f.Hosts[i].Jump = h.Name
		}
	}
	if f.Defaults.Jump == old {
		f.Defaults.Jump = h.Name
	}
	for name, p := range f.Presets {
		if p.Jump == old {
			p.Jump = h.Name
			f.Presets[name] = p
		}
	}
	if h.Jump == old {
		h.Jump = h.Name
	}
	if f.Policy != nil {
		if r, ok := f.Policy.Hosts[old]; ok {
			delete(f.Policy.Hosts, old)
			f.Policy.Hosts[h.Name] = r
		}
	}
}

// UsedAsJump lists hosts that jump via name.
func (f *HostsFile) UsedAsJump(name string) []string {
	var out []string
	if f.Defaults.Jump == name {
		out = append(out, "tenant defaults")
	}
	for n, p := range f.Presets {
		if p.Jump == name {
			out = append(out, "preset "+n)
		}
	}
	for _, h := range f.Hosts {
		if h.Jump == name {
			out = append(out, h.Name)
		}
	}
	return out
}

// LoadHosts reads hosts.yaml of tenant t (empty file if absent).
func LoadHosts(t string) (*HostsFile, error) {
	return HostsCache(nil).Load(t)
}

// HostsCache reuses validated inventories during a single alias refresh.
// Callers must treat the returned inventories as read-only until it ends.
type HostsCache map[string]struct {
	data []byte
	file *HostsFile
}

// Load reads the file again, reusing a previous parse only for identical input.
func (c HostsCache) Load(t string) (*HostsFile, error) {
	f, err := c.loadExisting(t)
	if os.IsNotExist(err) {
		if _, statErr := os.Lstat(paths.HostsFile(t)); os.IsNotExist(statErr) {
			return &HostsFile{Version: 1}, nil
		}
	}
	return f, err
}

// LoadExistingHosts reads hosts.yaml and reports a missing inventory as an error.
func LoadExistingHosts(t string) (*HostsFile, error) {
	return HostsCache(nil).loadExisting(t)
}

func (c HostsCache) loadExisting(t string) (*HostsFile, error) {
	b, err := readYAML(paths.HostsFile(t))
	if err != nil {
		return nil, err
	}
	if prev, ok := c[t]; ok && bytes.Equal(b, prev.data) {
		return prev.file, nil
	}
	var f HostsFile
	if err := decodeHosts(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", paths.HostsFile(t), err)
	}
	if f.Version == 0 {
		f.Version = 1
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("%s: unsupported version %d", paths.HostsFile(t), f.Version)
	}
	if err := f.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", paths.HostsFile(t), err)
	}
	if c != nil {
		entry := c[t]
		entry.data, entry.file = b, &f
		c[t] = entry
	}
	return &f, nil
}

// SaveHosts validates and atomically writes hosts.yaml.
func SaveHosts(t string, f *HostsFile) error {
	return writeHosts(t, f, fsutil.WriteLinked)
}

func writeHosts(t string, f *HostsFile, write func(string, []byte, os.FileMode) error) error {
	if err := f.Validate(); err != nil {
		return err
	}
	sort.SliceStable(f.Hosts, func(i, j int) bool { return f.Hosts[i].Name < f.Hosts[j].Name })
	f.Version = 1
	b, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	hdr := "# sx hosts for tenant " + t + ". Secrets are never stored here.\n"
	return write(paths.HostsFile(t), append([]byte(hdr), b...), 0o600)
}

var nameBadRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// FreeName derives a valid, unused host name from base (e.g. an address).
func (f *HostsFile) FreeName(base string) string {
	n := strings.Trim(nameBadRe.ReplaceAllString(base, "-"), ".-")
	if n == "" {
		n = "host"
	}
	if len(n) > 56 {
		n = n[:56]
	}
	name := n
	for i := 2; f.Find(name) != nil; i++ {
		name = fmt.Sprintf("%s-%d", n, i)
	}
	return name
}
