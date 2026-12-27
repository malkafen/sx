package app

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
)

// RemoveHostIfUnchanged deletes the host and its history only if the stored
// and resolved settings still match the host shown at confirmation.
func RemoveHostIfUnchanged(t string, confirmed HostView) error {
	return removeHost(t, confirmed.Name, &confirmed)
}

func hostRule(f *config.HostsFile, name string) *config.Rule {
	if f.Policy != nil {
		if rule, ok := f.Policy.Hosts[name]; ok {
			return &rule
		}
	}
	return nil
}

func (h HostView) checkDeletion(f *config.HostsFile) error {
	current := f.Find(h.Name)
	if current == nil {
		return fmt.Errorf("host %q: %w", h.Name, config.ErrNotFound)
	}
	if !reflect.DeepEqual(h.deleteRule, hostRule(f, h.Name)) || current.RequireBinding != h.Stored.RequireBinding ||
		!sameHost(*current, h.Stored) || !sameHost(f.ResolveHost(*current), h.Host) {
		return fmt.Errorf("host %q changed, review before deleting", h.Name)
	}
	return nil
}

// RemoveHost deletes a host and its history. Its stored password is dropped
// the next time the vault is written.
func RemoveHost(t, name string) error {
	return removeHost(t, name, nil)
}

func removeHost(t, name string, confirmed *HostView) error {
	return locked(func() error {
		err := editHostsLocked(t, func(f *config.HostsFile) error {
			return deleteRecord(f, name, confirmed)
		})
		if ok(err) {
			return historyResult(t, err, history.Forget(t, name))
		}
		return err
	})
}

func deleteRecord(f *config.HostsFile, name string, confirmed *HostView) error {
	if confirmed != nil {
		if err := confirmed.checkDeletion(f); err != nil {
			return err
		}
	}
	if users := f.UsedAsJump(name); len(users) > 0 {
		return fmt.Errorf("%s is the jump host of %s", name, strings.Join(users, ", "))
	}
	if !f.Remove(name) {
		return fmt.Errorf("host %q: %w", name, config.ErrNotFound)
	}
	return nil
}
