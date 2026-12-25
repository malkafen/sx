package app

import (
	"context"
	"fmt"

	"github.com/malkafen/sx/internal/config"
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
	d, err := vault.OpenContext(ctx, master)
	if err != nil {
		return nil, err
	}
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, err
	}
	return boundPasswords(d, f, t, hosts), nil
}

// Passwords returns vault passwords bound to the copy's destination and jumps.
func (s *CopySession) Passwords(ctx context.Context, master string) (map[string]string, error) {
	d, err := vault.OpenContext(ctx, master)
	if err != nil {
		return nil, err
	}
	return boundPasswords(d, s.hosts, s.req.Tenant, s.PasswordHosts()), nil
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
	for t, pws := range d.Tenants {
		if !config.TenantExists(t) {
			for name := range pws {
				d.Delete(t, name)
			}
			delete(d.Tenants, t)
			continue
		}
		f, err := config.LoadHosts(t)
		if err != nil {
			continue
		}
		for name := range pws {
			if f.Find(name) == nil {
				d.Delete(t, name)
			}
		}
	}
	return vault.Save(master, d)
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

// SetPassword stores the password of host (creating the vault if needed)
// and switches the host to password authentication.
func SetPassword(t, master, host, pw string) error {
	if pw == "" {
		return fmt.Errorf("empty password")
	}
	f, err := config.LoadHosts(t)
	if err != nil {
		return err
	}
	raw := f.Find(host)
	if raw == nil {
		return fmt.Errorf("host %q: %w", host, config.ErrNotFound)
	}
	if err := update(master, true, func(d *vault.Data) error {
		h := f.ResolveHost(*raw)
		d.Set(t, host, pw)
		d.Bind(t, host, Addr(&h))
		return nil
	}); err != nil {
		return err
	}
	return SetAuth(t, host, "password")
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

// MovePassword moves a stored password after a host rename.
func MovePassword(t, master, old, new string) error {
	return update(master, false, func(d *vault.Data) error {
		if pw, ok := d.Get(t, old); ok {
			addr := d.Bindings[t+"/"+old]
			d.Delete(t, old)
			d.Set(t, new, pw)
			if addr != "" {
				d.Bind(t, new, addr)
			}
		}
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
