// Package sshconfig generates sx's ssh_config, manages the Include line in
// ~/.ssh/config and imports existing ssh_config files.
package sshconfig

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// ErrBrokenTenants reports that the generated config omits unreadable tenants.
var ErrBrokenTenants = errors.New("ssh_config generated without broken tenants")

func loadAll(all map[string]*config.HostsFile, except string, cache config.HostsCache) []error {
	var errs []error
	for _, t := range config.Tenants() {
		if t == except || all[t] != nil {
			continue
		}
		f, err := cache.Load(t)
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
	lock, err := publicationLock(context.Background(), unix.LOCK_EX)
	if err != nil {
		return err
	}
	defer lock.Close()
	all := map[string]*config.HostsFile{}
	errs := loadAll(all, "", nil)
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
	return SyncContext(context.Background())
}

// SyncContext is Sync with a cancellable wait for other publishers.
func SyncContext(ctx context.Context) error {
	return syncHosts(ctx, map[string]*config.HostsFile{}, "")
}

// SyncTenant refreshes the aliases and returns the same inventory used for t.
// If t fails to load, it refreshes the other aliases and returns t's load error.
func SyncTenant(ctx context.Context, t string) (*config.HostsFile, error) {
	var f *config.HostsFile
	var loadErr error
	cache := config.HostsCache{}
	err := refresh(ctx, func(write bool) error {
		f, loadErr = cache.Load(t)
		all := map[string]*config.HostsFile{}
		if loadErr == nil && (len(f.Hosts) > 0 || config.TenantExists(t)) {
			all[t] = f
		}
		return publish(all, t, write, cache)
	})
	if loadErr != nil {
		return nil, loadErr
	}
	if err != nil && !errors.Is(err, ErrBrokenTenants) {
		if f == nil {
			if _, e := config.LoadHosts(t); e != nil {
				return nil, e
			}
		}
		return nil, err
	}
	return f, nil
}

func syncHosts(ctx context.Context, all map[string]*config.HostsFile, except string) error {
	cache := config.HostsCache{}
	return refresh(ctx, func(write bool) error {
		clear(all)
		return publish(all, except, write, cache)
	})
}

func publish(all map[string]*config.HostsFile, except string, write bool, cache config.HostsCache) error {
	errs := loadAll(all, except, cache)
	old, err := os.ReadFile(paths.GeneratedSSHConfig())
	data := Generate(all)
	if err != nil || !bytes.Equal(old, data) {
		if !write {
			return errNeedsWrite
		}
		if err := fsutil.WriteAtomic(paths.GeneratedSSHConfig(), data, 0o600); err != nil {
			return err
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %v", ErrBrokenTenants, errs)
	}
	return nil
}
