package app

import (
	"fmt"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

// MaxMasterAttempts is how many times the master password may be mistyped.
const MaxMasterAttempts = 3

// VaultExists reports whether tenant t has a vault.
func VaultExists(t string) bool { return vault.Exists(t) }

// OpenVault decrypts the vault of tenant t.
func OpenVault(t, master string) (*vault.Data, error) { return vault.Open(t, master) }

// Passwords returns the stored passwords of the given hosts.
func Passwords(t, master string, hosts []string) (map[string]string, error) {
	d, err := vault.Open(t, master)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, h := range hosts {
		if pw, ok := d.Passwords[h]; ok {
			out[h] = pw
		}
	}
	return out, nil
}

// HasPassword reports whether host has a stored password.
func HasPassword(t, master, host string) (bool, error) {
	d, err := vault.Open(t, master)
	if err != nil {
		return false, err
	}
	_, ok := d.Passwords[host]
	return ok, nil
}

// update opens (or, if create is set and none exists, creates) the vault,
// applies fn, drops passwords of hosts that no longer exist and saves.
func update(t, master string, create bool, fn func(d *vault.Data) error) error {
	d, err := vault.Open(t, master)
	if err == vault.ErrNoVault && create {
		if err := vault.ValidateMaster(master); err != nil {
			return err
		}
		d, err = &vault.Data{Passwords: map[string]string{}}, nil
	}
	if err != nil {
		return err
	}
	if err := fn(d); err != nil {
		return err
	}
	if f, err := config.LoadHosts(t); err == nil {
		for name := range d.Passwords {
			if f.Find(name) == nil {
				delete(d.Passwords, name)
			}
		}
	}
	return vault.Save(t, master, d)
}

// CreateVault creates an empty vault with a new master password.
func CreateVault(t, master string) error {
	if vault.Exists(t) {
		return fmt.Errorf("tenant %s already has a vault", t)
	}
	return update(t, master, true, func(*vault.Data) error { return nil })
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
	if f.Find(host) == nil {
		return fmt.Errorf("host %q: %w", host, config.ErrNotFound)
	}
	if err := update(t, master, true, func(d *vault.Data) error {
		d.Passwords[host] = pw
		return nil
	}); err != nil {
		return err
	}
	return SetAuth(t, host, "password")
}

// DeletePassword removes the stored password of host.
func DeletePassword(t, master, host string) error {
	return update(t, master, false, func(d *vault.Data) error {
		if _, ok := d.Passwords[host]; !ok {
			return fmt.Errorf("no password stored for %s", host)
		}
		delete(d.Passwords, host)
		return nil
	})
}

// MovePassword moves a stored password after a host rename.
func MovePassword(t, master, old, new string) error {
	return update(t, master, false, func(d *vault.Data) error {
		if pw, ok := d.Passwords[old]; ok {
			delete(d.Passwords, old)
			d.Passwords[new] = pw
		}
		return nil
	})
}

// ChangeMaster re-encrypts the vault with a new master password.
func ChangeMaster(t, old, new string) error {
	if err := vault.ValidateMaster(new); err != nil {
		return err
	}
	d, err := vault.Open(t, old)
	if err != nil {
		return err
	}
	return vault.Save(t, new, d)
}
