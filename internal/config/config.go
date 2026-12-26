// Package config holds tenants and host definitions.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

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

// ValidateTenant checks a tenant name.
func ValidateTenant(t string) error {
	if !tenantRe.MatchString(t) {
		return fmt.Errorf("invalid tenant name %q: use [a-z0-9-], up to 32 chars", t)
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
