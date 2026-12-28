package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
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
	if g := loadGlobal(); ValidateTenant(g.Current) == nil && TenantExists(g.Current) {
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
	if g.Current == t {
		return nil
	}
	if g.Current == "" && t == DefaultTenant {
		if st, err := os.Lstat(paths.GlobalConfig()); err == nil && st.Mode()&os.ModeSymlink != 0 {
			if name, err := RecordedTenant(); err == nil && name == t {
				return nil
			}
		}
	}
	g.Current = t
	return saveGlobal(g)
}

// Tenants lists tenant directories.
func Tenants() []string {
	ents, _ := os.ReadDir(paths.TenantsDir())
	var out []string
	for _, e := range ents {
		if tenantRe.MatchString(e.Name()) && TenantExists(e.Name()) {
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
	if err := fsutil.EnsureConfigDir(paths.TenantDir(t)); err != nil {
		return err
	}
	path := paths.HostsFile(t)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return err
	}
	err := writeHosts(t, &HostsFile{Version: 1}, fsutil.Create)
	if os.IsExist(err) {
		_, err = os.Stat(path)
	}
	return err
}

// CreateNamedTenant creates a user-selected tenant, including a modern "default".
func CreateNamedTenant(t string) error {
	if t == legacyDefaultTenant {
		if err := keepDefault(); err != nil {
			return err
		}
	}
	return CreateTenant(t)
}

func keepDefault() error {
	path := filepath.Join(paths.ConfigRoot(), ".keep-default")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
		return err
	}
	err := fsutil.Create(path, nil, 0o600)
	if os.IsExist(err) {
		return nil
	}
	return err
}

// RemoveTenant deletes tenant config and state.
func RemoveTenant(t string) error {
	if err := ValidateTenant(t); err != nil {
		return err
	}
	if t == DefaultTenant {
		if _, err := os.Lstat(paths.TenantDir(legacyDefaultTenant)); !os.IsNotExist(err) {
			if err := keepDefault(); err != nil {
				return err
			}
		}
	}
	if err := os.RemoveAll(paths.TenantDir(t)); err != nil {
		return err
	}
	if paths.TenantState(t) == paths.ResurrectDir() {
		if err := os.Remove(paths.HistoryFile(t)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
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

// NeedsDefaultMigration reports whether "default" looks like a legacy tenant.
func NeedsDefaultMigration() bool {
	if !TenantExists(legacyDefaultTenant) {
		return false
	}
	// A shared vault postdates the legacy name. Even a locked vault may
	// contain passwords keyed by the modern tenant name "default".
	_, globalErr := os.Lstat(paths.TenantDir(DefaultTenant))
	_, vaultErr := os.Lstat(paths.VaultFile())
	_, markerErr := os.Lstat(filepath.Join(paths.ConfigRoot(), ".keep-default"))
	return os.IsNotExist(globalErr) && os.IsNotExist(vaultErr) && os.IsNotExist(markerErr)
}

// MigrateDefault renames the legacy tenant "default" of sx <= 0.2 to
// "global". It reports whether anything was renamed.
func MigrateDefault() (bool, error) {
	return migrateDefault(saveGlobal)
}

func migrateDefault(save func(global) error) (bool, error) {
	if !NeedsDefaultMigration() {
		return false, nil
	}
	// A type error in another setting prevents saving the new name. Keep
	// the recorded tenant reachable until config.yaml can be updated.
	if g, err := readGlobal(); err != nil && g.Current == legacyDefaultTenant {
		return false, nil
	}
	old, next := paths.TenantDir(legacyDefaultTenant), paths.TenantDir(DefaultTenant)
	if err := os.Rename(old, next); err != nil {
		return false, err
	}
	if g, err := readGlobal(); err == nil && g.Current == legacyDefaultTenant {
		g.Current = DefaultTenant
		if err := save(g); err != nil {
			if undoErr := os.Rename(next, old); undoErr != nil {
				return true, fmt.Errorf("%w, undo rename: %w", err, undoErr)
			}
			return false, err
		}
	}
	return true, migrateDefaultState()
}

func migrateDefaultState() error {
	oldState, newState := paths.TenantState(legacyDefaultTenant), paths.TenantState(DefaultTenant)
	if _, err := os.Stat(oldState); err == nil {
		if _, err := os.Stat(newState); os.IsNotExist(err) {
			return os.Rename(oldState, newState)
		}
	}
	return nil
}
