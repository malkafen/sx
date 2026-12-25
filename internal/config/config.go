// Package config holds tenants and host definitions.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// DefaultTenant is used when no tenant was chosen yet.
const DefaultTenant = "global"

// legacyDefaultTenant is the default tenant of sx <= 0.2.
const legacyDefaultTenant = "default"

var (
	tenantRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,62}$`)
	safeRe   = regexp.MustCompile(`^[^\s"'\\#\x00-\x1f\x7f]+$`)
	groupRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)

	ErrNotFound = errors.New("not found")
)

// Host is one SSH destination.
type Host struct {
	Name           string            `yaml:"name" json:"name"`
	Host           string            `yaml:"host" json:"host"`
	Preset         string            `yaml:"preset,omitempty" json:"preset,omitempty"`
	Direct         bool              `yaml:"direct,omitempty" json:"direct,omitempty"`
	Port           int               `yaml:"port,omitempty" json:"port,omitempty"`
	User           string            `yaml:"user,omitempty" json:"user,omitempty"`
	Identity       string            `yaml:"identity,omitempty" json:"identity,omitempty"`
	Jump           string            `yaml:"jump,omitempty" json:"jump,omitempty"`
	NoDefaults     bool              `yaml:"no_defaults,omitempty" json:"no_defaults,omitempty"`
	RequireBinding bool              `yaml:"require_binding,omitempty" json:"-"`
	Auth           string            `yaml:"auth,omitempty" json:"auth,omitempty"`
	Groups         []string          `yaml:"groups,omitempty" json:"groups,omitempty"`
	Note           string            `yaml:"note,omitempty" json:"note,omitempty"`
	Options        map[string]string `yaml:"options,omitempty" json:"options,omitempty"`
}

// HostsFile is tenants/<t>/hosts.yaml.
type HostsFile struct {
	Version  int               `yaml:"version"`
	Defaults Preset            `yaml:"defaults,omitempty"`
	Presets  map[string]Preset `yaml:"presets,omitempty"`
	Policy   *Policy           `yaml:"policy,omitempty"`
	Hosts    []Host            `yaml:"hosts"`
}

// Alias is the ssh_config alias for a host in tenant t.
func Alias(t, name string) string {
	alias := t + "." + name
	if NumericAlias(alias) {
		return "_" + alias // Tenant names cannot start with an underscore.
	}
	return alias
}

// NumericAlias reserves digits and dots and IPv4 addresses with hexadecimal parts.
func NumericAlias(name string) bool {
	if !strings.ContainsAny(name, "xX") {
		return strings.Trim(name, "0123456789.") == ""
	}
	// getaddrinfo accepts inet_aton notation. The last part fills the remaining bytes.
	parts := strings.Split(name, ".")
	if len(parts) > 4 {
		return false
	}
	for i, part := range parts {
		bits := 8
		if i == len(parts)-1 {
			bits = 32 - 8*i
		}
		base := 10
		if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
			base, part = 16, part[2:]
		} else if strings.HasPrefix(part, "0") {
			base = 8
		}
		if _, err := strconv.ParseUint(part, base, bits); err != nil {
			return false
		}
	}
	return true
}

// IsPassword reports password authentication.
func (h *Host) IsPassword() bool { return h.Auth == "password" }

// ParseGroups splits a list like "prod, web" into groups, without repeats.
func ParseGroups(s string) ([]string, error) {
	var out []string
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !groupRe.MatchString(g) {
			return nil, fmt.Errorf("invalid group %q: use [A-Za-z0-9_.-], up to 32 chars", g)
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

// InGroup reports group membership.
func (h *Host) InGroup(g string) bool {
	for _, x := range h.Groups {
		if x == g {
			return true
		}
	}
	return false
}

// allowedOptions maps lower-case ssh_config keys to canonical names. Keys that
// execute local commands are intentionally absent.
var allowedOptions = map[string]string{}

func init() {
	for _, k := range []string{
		"AddKeysToAgent", "AddressFamily", "CertificateFile", "Ciphers", "Compression",
		"ConnectTimeout", "ConnectionAttempts", "ControlMaster", "ControlPath", "ControlPersist",
		"DynamicForward", "ExitOnForwardFailure", "ForwardAgent", "ForwardX11", "ForwardX11Trusted",
		"HostKeyAlgorithms", "HostKeyAlias", "IdentitiesOnly", "IPQoS", "KbdInteractiveAuthentication",
		"KexAlgorithms", "LocalForward", "LogLevel", "MACs", "NumberOfPasswordPrompts",
		"PasswordAuthentication", "PreferredAuthentications", "PubkeyAcceptedAlgorithms",
		"PubkeyAuthentication", "RemoteForward", "RequestTTY", "SendEnv", "ServerAliveCountMax",
		"ServerAliveInterval", "SetEnv", "StrictHostKeyChecking", "TCPKeepAlive",
		"UpdateHostKeys", "UserKnownHostsFile", "VerifyHostKeyDNS",
	} {
		allowedOptions[strings.ToLower(k)] = k
	}
}

// CanonicalOption returns the canonical name of an allowed ssh_config option.
func CanonicalOption(k string) (string, bool) {
	c, ok := allowedOptions[strings.ToLower(k)]
	return c, ok
}

// ValidateTenant checks a tenant name.
func ValidateTenant(t string) error {
	if !tenantRe.MatchString(t) {
		return fmt.Errorf("invalid tenant name %q: use [a-z0-9-], up to 32 chars", t)
	}
	return nil
}

// Validate checks a single host (references are checked by HostsFile.Validate).
func (h *Host) Validate() error {
	if !hostRe.MatchString(h.Name) {
		return fmt.Errorf("invalid host name %q: use [A-Za-z0-9._-], must not start with '.'", h.Name)
	}
	if h.Host == "" || !safeRe.MatchString(h.Host) || strings.HasPrefix(h.Host, "-") {
		return fmt.Errorf("host %s: invalid address %q", h.Name, h.Host)
	}
	if err := h.Settings().validate(); err != nil {
		return fmt.Errorf("host %s: %w", h.Name, err)
	}
	switch h.Auth {
	case "", "key", "password":
	default:
		return fmt.Errorf("host %s: auth must be key or password", h.Name)
	}
	for _, g := range h.Groups {
		if !groupRe.MatchString(g) {
			return fmt.Errorf("host %s: invalid group %q", h.Name, g)
		}
	}
	if strings.ContainsAny(h.Note, "\n\r") {
		return fmt.Errorf("host %s: note must be one line", h.Name)
	}
	for k, v := range h.Options {
		c, ok := CanonicalOption(k)
		if !ok {
			return fmt.Errorf("host %s: ssh option %q is not allowed", h.Name, k)
		}
		if c != k {
			return fmt.Errorf("host %s: write option as %q", h.Name, c)
		}
		if v == "" || strings.ContainsAny(v, "\"\n\r\x00") {
			return fmt.Errorf("host %s: invalid value for %s", h.Name, k)
		}
	}
	return nil
}

// Validate checks all hosts, uniqueness and jump references.
func (f *HostsFile) Validate() error {
	if err := f.validatePreset("defaults", f.Defaults); err != nil {
		return err
	}
	for name, p := range f.Presets {
		if err := ValidatePresetName(name); err != nil {
			return err
		}
		if err := f.validatePreset(name, p); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for i := range f.Hosts {
		if name := f.Hosts[i].Preset; name != "" {
			if _, ok := f.Presets[name]; !ok {
				return fmt.Errorf("host %s: unknown preset %q", f.Hosts[i].Name, name)
			}
		}
		h := &f.Hosts[i]
		if err := h.Validate(); err != nil {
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
	*p = h
	return nil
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
	b, err := os.ReadFile(paths.HostsFile(t))
	if os.IsNotExist(err) {
		return &HostsFile{Version: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var f HostsFile
	if err := yaml.Unmarshal(b, &f); err != nil {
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
	return &f, nil
}

// SaveHosts validates and atomically writes hosts.yaml.
func SaveHosts(t string, f *HostsFile) error {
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
	return fsutil.WriteAtomic(paths.HostsFile(t), append([]byte(hdr), b...), 0o600)
}

// ParseAddress parses [user@]host[:port]; IPv6 as [addr]:port.
func ParseAddress(s string) (user, host string, port int, err error) {
	if i := strings.LastIndex(s, "@"); i >= 0 {
		user, s = s[:i], s[i+1:]
		if user == "" {
			return "", "", 0, fmt.Errorf("empty user in address")
		}
		if strings.Contains(user, "@") {
			return "", "", 0, fmt.Errorf("invalid user %q: unexpected @", user)
		}
	}
	host = s
	var suffix string
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", "", 0, fmt.Errorf("invalid address %q", s)
		}
		host = s[1:end]
		suffix = s[end+1:]
		if suffix != "" && !strings.HasPrefix(suffix, ":") {
			return "", "", 0, fmt.Errorf("invalid address %q", s)
		}
	} else if strings.Count(s, ":") == 1 {
		i := strings.Index(s, ":")
		host, suffix = s[:i], s[i:]
	}
	if suffix != "" {
		port, err = strconv.Atoi(suffix[1:])
		if err != nil || port < 1 || port > 65535 {
			return "", "", 0, fmt.Errorf("invalid port in %q", s)
		}
	}
	if host == "" {
		return "", "", 0, fmt.Errorf("empty host in %q", s)
	}
	return user, host, port, nil
}

// global is config.yaml. Keys of older versions (save, tenant_save) are
// ignored on read and dropped on the next write.
type global struct {
	Current string `yaml:"current,omitempty"`
	Prefix  string `yaml:"prefix,omitempty"`
	Detach  *bool  `yaml:"detach,omitempty"`
	// Stats shows the load of the focused pane's host in the tab bar (on
	// by default).
	Stats *bool `yaml:"stats,omitempty"`
	OSC52 *bool `yaml:"osc52,omitempty"`
	// RenumberTabs closes the gap a closed tab leaves (off: numbers stay).
	RenumberTabs *bool `yaml:"renumber_tabs,omitempty"`
	// CloseToLast shows the tab shown before a closed one (off: its neighbour).
	CloseToLast *bool `yaml:"close_to_last,omitempty"`
	// ShareListen is where an agent reads the shared panes.
	ShareListen string `yaml:"share_listen,omitempty"`
	// Restore* control saved tabs and panes (see RestoreSettings). Kept raw
	// so that a value of the wrong type falls back to its default instead of
	// becoming zero, and is written back unchanged.
	RestoreLayout   *rawValue `yaml:"restore,omitempty"`
	RestoreText     *rawValue `yaml:"restore_text,omitempty"`
	RestoreLines    *rawValue `yaml:"restore_lines,omitempty"`
	RestoreInterval *rawValue `yaml:"restore_interval,omitempty"`
	RestoreMaxMB    *rawValue `yaml:"restore_max_mb,omitempty"`
	RestoreDays     *rawValue `yaml:"restore_days,omitempty"`
}

// rawValue keeps a YAML value undecoded; decoding it never fails.
type rawValue struct{ node *yaml.Node }

func (r *rawValue) UnmarshalYAML(n *yaml.Node) error { r.node = n; return nil }
func (r rawValue) MarshalYAML() (any, error)         { return r.node, nil }

// decode stores the value in p (a pointer to a pointer); false if absent or
// of another type. A non-empty tag (e.g. "!!int": yaml.v3 truncates 1.5 into
// an int) is required unless the value is null.
func (r *rawValue) decode(tag string, p any) bool {
	if r == nil || r.node == nil {
		return false
	}
	if t := r.node.ShortTag(); tag != "" && t != tag && t != "!!null" {
		return false
	}
	return r.node.Decode(p) == nil
}

func saveGlobal(g global) error {
	b, _ := yaml.Marshal(g)
	return fsutil.WriteAtomic(paths.GlobalConfig(), b, 0o600)
}

// HasAddress reports whether h points at user@host:port (port 0 = 22).
func (h *Host) HasAddress(user, host string, port int) bool {
	norm := func(p int) int {
		if p == 0 {
			return 22
		}
		return p
	}
	return strings.EqualFold(h.Host, host) && h.User == user && norm(h.Port) == norm(port)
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

func loadGlobal() global {
	g, _ := readGlobal()
	return g
}

// readGlobal fails when config.yaml exists but cannot be read or parsed;
// writers must not save over it then, or the user's settings are lost.
func readGlobal() (global, error) {
	var g global
	err := readGlobalInto(&g)
	return g, err
}

func readGlobalInto(dst any) error {
	b, err := os.ReadFile(paths.GlobalConfig())
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(paths.GlobalConfig()); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("%s: %w", paths.GlobalConfig(), err)
	}
	return nil
}

// RecordedTenant returns the saved tenant or global if current is absent.
// An error with a nonempty name is a warning about other settings.
func RecordedTenant() (string, error) {
	var doc yaml.Node
	if err := readGlobalInto(&doc); err != nil {
		return "", err
	}
	// Decode current separately so an unrelated type error cannot hide it.
	// An absent key keeps the default, while an explicit null clears the pointer.
	fallback := DefaultTenant
	choice := struct {
		Current *string `yaml:"current"`
	}{&fallback}
	if err := doc.Decode(&choice); err != nil {
		if e, ok := err.(*yaml.TypeError); ok && len(e.Errors) > 0 {
			err = errors.New(e.Errors[0])
		}
		return "", fmt.Errorf("%s: current: %w", paths.GlobalConfig(), err)
	}
	if choice.Current == nil {
		return "", fmt.Errorf("%s: current cannot be null", paths.GlobalConfig())
	}
	if ValidateTenant(*choice.Current) != nil {
		if len(*choice.Current) > 32 {
			return "", fmt.Errorf("%s: current exceeds 32 bytes", paths.GlobalConfig())
		}
		return "", fmt.Errorf("%s: invalid current tenant %q", paths.GlobalConfig(), *choice.Current)
	}
	if err := doc.Decode(&global{}); err != nil {
		return *choice.Current, fmt.Errorf("%s: %w", paths.GlobalConfig(), err)
	}
	return *choice.Current, nil
}

// CurrentTenant resolves the TUI tenant: flag > last used tenant (config.yaml) > global.
// A last used tenant that no longer exists falls back to global.
func CurrentTenant(flag string) string {
	if flag != "" {
		return flag
	}
	if g := loadGlobal(); g.Current != "" && TenantExists(g.Current) {
		return g.Current
	}
	return DefaultTenant
}

// DetachEnabled reports whether the TUI runs under the sx server (config.yaml
// detach, on by default).
func DetachEnabled() bool {
	g := loadGlobal()
	return g.Detach == nil || *g.Detach
}

// StatsEnabled reports whether the tab bar shows the load of the focused
// pane's host (config.yaml stats, on by default).
func StatsEnabled() bool {
	g := loadGlobal()
	return g.Stats == nil || *g.Stats
}

// OSC52Enabled reports whether sessions may set the local clipboard.
func OSC52Enabled() bool {
	g := loadGlobal()
	return g.OSC52 == nil || *g.OSC52
}

// RenumberTabs reports whether the tabs after a closed one move down a
// number (config.yaml renumber_tabs, off by default).
func RenumberTabs() bool {
	g := loadGlobal()
	return g.RenumberTabs != nil && *g.RenumberTabs
}

// CloseToLast reports whether closing the shown tab shows the tab shown
// before it rather than its neighbour (config.yaml close_to_last, off by
// default).
func CloseToLast() bool {
	g := loadGlobal()
	return g.CloseToLast != nil && *g.CloseToLast
}

// DefaultShareListen keeps shared panes to this machine.
const DefaultShareListen = "127.0.0.1:0"

// ShareListen is the address (host:port, port 0 any free one) an agent
// reads the panes shared with it on.
func ShareListen() string {
	if g := loadGlobal(); g.ShareListen != "" {
		return g.ShareListen
	}
	return DefaultShareListen
}

// Restore holds the settings of saved tabs and panes.
type Restore struct {
	Layout   bool
	Text     bool
	Lines    int
	Interval time.Duration // 0: no periodic snapshots
	MaxBytes int64
	MaxAge   time.Duration
}

// Upper bounds of the restore* keys, applied before converting to durations
// and byte sizes so that they cannot overflow.
const (
	maxRestoreLines    = 1000
	maxRestoreInterval = 7 * 24 * 60 // minutes
	maxRestoreMB       = 10240
	maxRestoreDays     = 3650
)

// RestoreSettings reads the restore* keys of config.yaml; absent, negative,
// zero (restore_interval: 0 means off) or ill-typed values fall back to the
// defaults, too large ones are cut to the maximum.
func RestoreSettings() Restore {
	g := loadGlobal()
	flag := func(v *rawValue, def bool) bool {
		var p *bool
		if !v.decode("", &p) || p == nil {
			return def
		}
		return *p
	}
	num := func(v *rawValue, def, hi int, zero bool) int {
		var p *int
		if !v.decode("!!int", &p) || p == nil || *p < 0 || (*p == 0 && !zero) {
			return def
		}
		return min(*p, hi)
	}
	return Restore{
		Layout:   flag(g.RestoreLayout, true),
		Text:     flag(g.RestoreText, false),
		Lines:    num(g.RestoreLines, 100, maxRestoreLines, false),
		Interval: time.Duration(num(g.RestoreInterval, 30, maxRestoreInterval, true)) * time.Minute,
		MaxBytes: int64(num(g.RestoreMaxMB, 10, maxRestoreMB, false)) << 20,
		MaxAge:   time.Duration(num(g.RestoreDays, 30, maxRestoreDays, false)) * 24 * time.Hour,
	}
}

// SetCurrentTenant persists the active tenant.
func SetCurrentTenant(t string) error {
	g, err := readGlobal()
	if err != nil {
		return err
	}
	g.Current = t
	return saveGlobal(g)
}

// Tenants lists tenant directories.
func Tenants() []string {
	ents, _ := os.ReadDir(paths.TenantsDir())
	var out []string
	for _, e := range ents {
		if e.IsDir() && tenantRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// TenantExists reports whether the tenant directory exists.
func TenantExists(t string) bool {
	st, err := os.Stat(paths.TenantDir(t))
	return err == nil && st.IsDir()
}

// CreateTenant creates the tenant directory.
func CreateTenant(t string) error {
	if err := ValidateTenant(t); err != nil {
		return err
	}
	if err := fsutil.EnsureDir(paths.TenantDir(t)); err != nil {
		return err
	}
	if _, err := os.Stat(paths.HostsFile(t)); os.IsNotExist(err) {
		return SaveHosts(t, &HostsFile{Version: 1})
	}
	return nil
}

// RemoveTenant deletes tenant config and state.
func RemoveTenant(t string) error {
	if err := ValidateTenant(t); err != nil {
		return err
	}
	if err := os.RemoveAll(paths.TenantDir(t)); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Clean(paths.TenantState(t)))
}

// EnsureTenant validates t and creates it if it is the default tenant.
func EnsureTenant(t string) error {
	if err := ValidateTenant(t); err != nil {
		return err
	}
	if TenantExists(t) {
		return nil
	}
	if t == DefaultTenant {
		return CreateTenant(t)
	}
	return fmt.Errorf("tenant %q %w", t, ErrNotFound)
}

// MigrateDefault renames the tenant "default" of sx <= 0.2 to "global" if
// "global" does not exist yet. It reports whether anything was renamed.
func MigrateDefault() (bool, error) {
	if !TenantExists(legacyDefaultTenant) || TenantExists(DefaultTenant) {
		return false, nil
	}
	// A type error in another setting prevents saving the new name. Keep
	// the recorded tenant reachable until config.yaml can be updated.
	if g, err := readGlobal(); err != nil && g.Current == legacyDefaultTenant {
		return false, nil
	}
	if err := os.Rename(paths.TenantDir(legacyDefaultTenant), paths.TenantDir(DefaultTenant)); err != nil {
		return false, err
	}
	oldState, newState := paths.TenantState(legacyDefaultTenant), paths.TenantState(DefaultTenant)
	if _, err := os.Stat(oldState); err == nil {
		if _, err := os.Stat(newState); os.IsNotExist(err) {
			if err := os.Rename(oldState, newState); err != nil {
				return true, err
			}
		}
	}
	if g, err := readGlobal(); err == nil && g.Current == legacyDefaultTenant {
		g.Current = DefaultTenant
		return true, saveGlobal(g)
	}
	return true, nil
}
