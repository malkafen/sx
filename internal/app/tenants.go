package app

import (
	"context"
	"fmt"
	"os"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/sshconfig"
)

// Tenants lists existing tenants.
func Tenants() []string { return config.Tenants() }

// TenantExists reports whether tenant t exists.
func TenantExists(t string) bool { return config.TenantExists(t) }

// CreateTenant creates tenant t.
func CreateTenant(t string) error {
	if config.TenantExists(t) {
		return fmt.Errorf("tenant %s already exists", t)
	}
	return config.CreateNamedTenant(t)
}

// UseTenant makes t the tenant sx opens next time.
func UseTenant(t string) error { return config.SetCurrentTenant(t) }

// RemoveTenant deletes tenant t with its hosts, vault and history.
func RemoveTenant(t string) error {
	return removeTenant(t, nil)
}

// PrepareTenantRemoval returns a removal that checks the confirmed directory
// again under the configuration lock.
func PrepareTenantRemoval(t string) (func() error, error) {
	before, err := tenantDirectory(t)
	if err != nil {
		return nil, err
	}
	return func() error { return removeTenant(t, before) }, nil
}

func tenantDirectory(t string) (os.FileInfo, error) {
	dir, err := os.Stat(paths.TenantDir(t))
	if err != nil || !dir.IsDir() {
		return nil, fmt.Errorf("tenant %q: %w", t, config.ErrNotFound)
	}
	return dir, nil
}

func removeTenant(t string, before os.FileInfo) error {
	err := locked(func() error {
		now, err := tenantDirectory(t)
		if err != nil {
			return err
		}
		if before != nil && (!os.SameFile(before, now) || !before.ModTime().Equal(now.ModTime())) {
			return fmt.Errorf("tenant %s changed, review it before deleting", t)
		}
		return config.RemoveTenant(t)
	})
	if err != nil {
		return err
	}
	if err := sshconfig.Regenerate(); err != nil {
		return &Warning{err}
	}
	return nil
}

// NextTenant returns the tenant after (or before, if d < 0) cur.
func NextTenant(cur string, d int) string {
	ts := config.Tenants()
	if len(ts) == 0 {
		return cur
	}
	i := 0
	for j, t := range ts {
		if t == cur {
			i = j
			break
		}
	}
	return ts[((i+d)%len(ts)+len(ts))%len(ts)]
}

// MigrateDefault serializes a legacy rename with creation of the shared vault.
func MigrateDefault(ctx context.Context) (bool, error) {
	if !config.NeedsDefaultMigration() {
		return false, nil
	}
	var moved bool
	err := lockedContext(ctx, func() error {
		var err error
		moved, err = config.MigrateDefault()
		return err
	})
	return moved, err
}
