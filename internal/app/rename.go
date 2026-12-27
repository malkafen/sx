package app

import (
	"fmt"
	"os"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

// Key authentication does not rule out a saved password. Only the
// encrypted vault can establish whether an entry exists.
func mayHaveVault() bool {
	_, err := os.Lstat(paths.VaultFile())
	return !os.IsNotExist(err)
}

func replaceHost(f *config.HostsFile, original, h config.Host) error {
	if prev := f.Find(original.Name); prev != nil {
		if !sameHost(*prev, original) {
			return fmt.Errorf("host %q changed, reopen the form", original.Name)
		}
		h.RequireBinding = prev.RequireBinding || (Addr(prev) != Addr(&h) && (prev.IsPassword() || mayHaveVault()))
	}
	return f.Replace(original.Name, h)
}

// PasswordReplacement binds a newly entered password to the login address
// resolved when the edit form was open. An empty Value keeps the old password.
type PasswordReplacement struct {
	Value, Address string
}

// RenamePasswordHost renames a host and moves its saved password or stores
// the supplied replacement. It reports whether the new name has a password.
func RenamePasswordHost(t, master string, original, h config.Host, replacement PasswordReplacement) (bool, error) {
	if original.Name == h.Name {
		return false, fmt.Errorf("choose a different name for %s", original.Name)
	}
	var stored bool
	err := locked(func() error {
		var err error
		stored, err = renamePasswordLocked(t, master, original, h, replacement)
		if ok(err) {
			return historyResult(t, err, history.Rename(t, original.Name, h.Name))
		}
		return err
	})
	return stored, err
}

func renamePasswordLocked(t, master string, original, h config.Host, replacement PasswordReplacement) (bool, error) {
	d, err := vault.Open(master)
	if err != nil {
		return false, err
	}
	f, source, err := renameInventory(t, original, h)
	if err != nil {
		return false, err
	}
	raw := f.Find(h.Name)
	if replacement.Value != "" {
		raw.RequireBinding = false
	}
	_, orphan := d.Get(t, h.Name)
	copied, err := stageRename(d, t, source, f.ResolveHost(*raw), replacement)
	if err != nil {
		return false, err
	}
	if !copied && !orphan {
		return false, saveHosts(t, f)
	}
	if err := vault.Save(master, d); err != nil {
		return false, err
	}
	err = saveHosts(t, f)
	stored := copied && ok(err)
	discard := h.Name
	if stored {
		discard = original.Name
	}
	return stored, finishRename(d, t, master, discard, err)
}

func renameInventory(t string, original, h config.Host) (*config.HostsFile, config.Host, error) {
	f, err := config.LoadExistingHosts(t)
	if err != nil {
		return nil, config.Host{}, err
	}
	if prev := f.Find(original.Name); prev != nil {
		original.RequireBinding = prev.RequireBinding
	}
	if err := replaceHost(f, original, h); err != nil {
		return nil, config.Host{}, err
	}
	if err := f.Validate(); err != nil {
		return nil, config.Host{}, err
	}
	return f, original, nil
}

// Keep both names bound until the inventory is published. After an
// interruption, the next vault update prunes the name absent from the inventory.
func stageRename(d *vault.Data, t string, from, to config.Host, replacement PasswordReplacement) (bool, error) {
	if replacement.Value != "" && replacement.Address != Addr(&to) {
		return false, fmt.Errorf("host %q changed, reopen the form", from.Name)
	}
	// The validated inventory on disk still contains the source. Replace
	// already rejected live destinations, so a leftover copy is safe to drop.
	prunePasswords(d)
	d.Delete(t, to.Name)
	pw, found := d.Get(t, from.Name)
	addr := d.Bindings[t+"/"+from.Name]
	if found && addr == "" {
		if from.RequireBinding {
			return false, fmt.Errorf("set or delete the stored password for %s before renaming", from.Name)
		}
		addr = Addr(&from)
		d.Bind(t, from.Name, addr)
	}
	if replacement.Value != "" {
		pw, addr = replacement.Value, replacement.Address
	} else if !found {
		return false, nil
	}
	d.Set(t, to.Name, pw)
	d.Bind(t, to.Name, addr)
	return true, nil
}

func finishRename(d *vault.Data, t, master, discard string, saveErr error) error {
	if _, exists := d.Get(t, discard); !exists {
		return saveErr
	}
	d.Delete(t, discard)
	if err := vault.Save(master, d); err != nil {
		cleanup := fmt.Errorf("extra password for %s remains: %w", discard, err)
		if w, ok := saveErr.(*Warning); ok {
			return &Warning{fmt.Errorf("%w, %w", w.Err, cleanup)}
		}
		if saveErr != nil {
			cleanup = fmt.Errorf("%w, %w", saveErr, cleanup)
		}
		if ok(saveErr) {
			return &Warning{cleanup}
		}
		return cleanup
	}
	return saveErr
}
