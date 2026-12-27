package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

// MaxMasterAttempts is how many times the master password may be mistyped.
const MaxMasterAttempts = 3

// VaultExists reports whether the shared vault has been created.
func VaultExists() bool { return vault.Exists() }

// CheckMaster verifies the master password by decrypting the vault.
func CheckMaster(master string) error {
	_, err := vault.Open(master)
	return err
}

// Passwords returns the stored passwords of the given hosts of tenant t.
func Passwords(t, master string, hosts []string) (map[string]string, error) {
	return PasswordsContext(context.Background(), t, master, hosts)
}

// PasswordsContext is like Passwords with a cancellable vault unlock.
func PasswordsContext(ctx context.Context, t, master string, hosts []string) (map[string]string, error) {
	return passwords(ctx, t, master, hosts, nil)
}

// Passwords checks vault bindings against the inventory used for this connection.
func (s *Session) Passwords(ctx context.Context, master string) (map[string]string, error) {
	return passwords(ctx, s.req.Tenant, master, s.PasswordHosts(), s.matched)
}

// Passwords returns vault passwords bound to the copy's destination and jumps.
func (s *CopySession) Passwords(ctx context.Context, master string) (map[string]string, error) {
	return passwords(ctx, s.req.Tenant, master, s.PasswordHosts(), s.hosts)
}

func passwords(ctx context.Context, t, master string, hosts []string, f *config.HostsFile) (map[string]string, error) {
	d, err := vault.OpenContext(ctx, master)
	if err != nil {
		return nil, err
	}
	if f == nil {
		f, err = config.LoadHosts(t)
		if err != nil {
			return nil, err
		}
	}
	return boundPasswords(d, f, t, hosts), nil
}

func boundPasswords(d *vault.Data, f *config.HostsFile, t string, hosts []string) map[string]string {
	out := map[string]string{}
	for _, name := range hosts {
		raw := f.Find(name)
		pw, ok := d.Get(t, name)
		if !ok || raw == nil {
			continue
		}
		h := f.ResolveHost(*raw)
		addr := d.Bindings[t+"/"+name]
		// Legacy entries predate inheritance. Their original address is the stored host.
		if addr == "" && !raw.RequireBinding {
			addr = Addr(raw)
		}
		if addr == Addr(&h) {
			out[name] = pw
		}
	}
	return out
}

// PreparedAddress is the destination resolved for this login,
// or empty when no such destination is available.
func (s *Session) PreparedAddress() string {
	if s.addr == nil && len(s.chain) != 0 {
		return Addr(s.chain[0])
	}
	if s.addr != nil {
		return Addr(s.addr.resolved)
	}
	return ""
}

// HasPassword reports whether host of tenant t has a stored password.
func HasPassword(t, master, host string) (bool, error) {
	d, err := vault.Open(master)
	if err != nil {
		return false, err
	}
	_, ok := d.Get(t, host)
	return ok, nil
}

// update opens (or, if create is set and none exists, creates) the vault,
// applies fn, drops passwords of tenants and hosts that no longer exist and
// saves, all under the lock.
func update(master string, create bool, fn func(d *vault.Data) error) error {
	return locked(func() error { return updateLocked(master, create, fn) })
}

func updateLocked(master string, create bool, fn func(d *vault.Data) error) error {
	d, err := vault.Open(master)
	if err == vault.ErrNoVault && create {
		if err := vault.ValidateMaster(master); err != nil {
			return err
		}
		d, err = &vault.Data{}, nil
	}
	if err != nil {
		return err
	}
	if err := fn(d); err != nil {
		return err
	}
	prunePasswords(d)
	return vault.Save(master, d)
}

func prunePasswords(d *vault.Data) {
	// A broken or inaccessible link is still a tenant. Only a complete
	// listing can establish that its directory entry was removed.
	entries, err := os.ReadDir(paths.TenantsDir())
	if err != nil {
		return
	}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	for t, pws := range d.Tenants {
		// Directory listings preserve case even on case-insensitive volumes.
		if _, err := os.Lstat(paths.TenantDir(t)); !present[t] && os.IsNotExist(err) {
			for name := range pws {
				d.Delete(t, name)
			}
			delete(d.Tenants, t)
			continue
		}
		f, err := config.LoadExistingHosts(t)
		if err != nil {
			continue
		}
		for name := range pws {
			if f.Find(name) == nil {
				d.Delete(t, name)
			}
		}
	}
}

// CreateVault creates an empty vault with a new master password.
func CreateVault(master string) error {
	if vault.Exists() {
		return fmt.Errorf("the vault already exists")
	}
	return update(master, true, func(*vault.Data) error { return nil })
}

// PruneVault drops passwords of removed tenants and hosts.
func PruneVault(master string) error {
	return update(master, false, func(*vault.Data) error { return nil })
}

// ErrPasswordStored indicates that a vault save succeeded but publishing
// the authentication settings in hosts.yaml failed.
var ErrPasswordStored = errors.New("password stored, hosts.yaml unchanged · retry with ctrl+p")

// SetPassword stores the password of host (creating the vault if needed)
// and switches the host to password authentication.
func SetPassword(t, master, host, pw string) error {
	return SetPasswordAt(t, master, host, pw, "")
}

// SetPasswordAt is like SetPassword but requires the resolved address to match
// expected when it is nonempty.
func SetPasswordAt(t, master, host, pw, expected string) error {
	return PasswordTarget{Address: expected}.Store(t, master, host, pw)
}

// Store rechecks the target under the inventory lock before writing the vault.
func (p PasswordTarget) Store(t, master, host, pw string) error {
	if pw == "" {
		return fmt.Errorf("empty password")
	}
	stored := false
	err := editHosts(t, func(f *config.HostsFile) error {
		raw := f.Find(host)
		if raw == nil {
			return fmt.Errorf("host %q: %w", host, config.ErrNotFound)
		}
		h := f.ResolveHost(*raw)
		addr := Addr(&h)
		if !p.matches(f, host, addr) {
			return fmt.Errorf("%s changed", host)
		}
		if err := updateLocked(master, true, func(d *vault.Data) error {
			d.Set(t, host, pw)
			d.Bind(t, host, addr)
			return nil
		}); err != nil {
			return err
		}
		if raw.Auth == "password" && !raw.RequireBinding {
			return errNoChange
		}
		stored = true
		raw.Auth, raw.RequireBinding = "password", false
		return nil
	})
	if stored && !ok(err) {
		return fmt.Errorf("%w: %w", ErrPasswordStored, err)
	}
	return err
}

// DeletePassword removes the stored password of host.
func DeletePassword(t, master, host string) error {
	return update(master, false, func(d *vault.Data) error {
		if _, ok := d.Get(t, host); !ok {
			return fmt.Errorf("no password stored for %s", host)
		}
		d.Delete(t, host)
		return nil
	})
}

// ChangeMaster re-encrypts the vault with a new master password.
func ChangeMaster(old, new string) error {
	if err := vault.ValidateMaster(new); err != nil {
		return err
	}
	return locked(func() error {
		d, err := vault.Open(old)
		if err != nil {
			return err
		}
		return vault.Save(new, d)
	})
}
