// Package sshconfig generates sx's ssh_config, manages the Include line in
// ~/.ssh/config and imports existing ssh_config files.
package sshconfig

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// ErrBrokenTenants reports that the generated config omits unreadable tenants.
var ErrBrokenTenants = errors.New("ssh_config generated without broken tenants")

func loadAll(all map[string]*config.HostsFile, except string) []error {
	var errs []error
	for _, t := range config.Tenants() {
		if t == except {
			continue
		}
		f, err := config.LoadHosts(t)
		if err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", t, err))
			continue
		}
		all[t] = f
	}
	return errs
}

// Regenerate writes the generated ssh_config from all tenants.
func Regenerate() error {
	all := map[string]*config.HostsFile{}
	errs := loadAll(all, "")
	if err := fsutil.WriteAtomic(paths.GeneratedSSHConfig(), Generate(all), 0o600); err != nil {
		return err
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrBrokenTenants, errs)
	}
	return nil
}

// Sync rewrites ssh_config when it no longer matches hosts.yaml, e.g. after a
// hand edit. Broken tenants are omitted and reported as ErrBrokenTenants.
func Sync() error {
	return SyncWithout("")
}

// SyncWithout refreshes aliases after tenant t failed to load, without retrying it.
func SyncWithout(t string) error {
	return syncHosts(map[string]*config.HostsFile{}, t)
}

// SyncTenant refreshes the aliases and returns the same inventory used for t.
// If t fails to load, it refreshes the other aliases and returns t's load error.
func SyncTenant(t string) (*config.HostsFile, error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		_ = SyncWithout(t)
		return nil, err
	}
	all := map[string]*config.HostsFile{}
	if len(f.Hosts) > 0 || config.TenantExists(t) {
		all[t] = f
	}
	if err := syncHosts(all, t); err != nil && !errors.Is(err, ErrBrokenTenants) {
		return nil, err
	}
	return f, nil
}

func syncHosts(all map[string]*config.HostsFile, except string) error {
	errs := loadAll(all, except)
	old, err := os.ReadFile(paths.GeneratedSSHConfig())
	data := Generate(all)
	if err != nil || !bytes.Equal(old, data) {
		if err := fsutil.WriteAtomic(paths.GeneratedSSHConfig(), data, 0o600); err != nil {
			return err
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrBrokenTenants, errs)
	}
	return nil
}
