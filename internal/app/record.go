package app

import (
	"os"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

// Lock the tenant directory because saving replaces hosts.yaml. Vault writes
// can hold the global configuration lock during key derivation.
func inventoryLock(t string, mode int) (*os.File, error) {
	dir, err := os.Open(paths.TenantDir(t))
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), mode); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func writeInventory(t string, f *config.HostsFile) error {
	if err := fsutil.EnsureConfigDir(paths.TenantDir(t)); err != nil {
		return err
	}
	dir, err := inventoryLock(t, unix.LOCK_EX)
	if err != nil {
		return err
	}
	defer dir.Close()
	return config.SaveHosts(t, f)
}

// History is best effort. An edit must not delay a command that just timed out.
func (s *Session) record(r history.Record) {
	if len(s.recorded) == 0 {
		return
	}
	dir, err := inventoryLock(s.req.Tenant, unix.LOCK_SH|unix.LOCK_NB)
	if err != nil {
		return
	}
	defer dir.Close()
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return
	}
	current, err := f.Chain(r.Host)
	if err != nil || !slices.EqualFunc(s.recorded, current, sameDestination) {
		return
	}
	_ = history.Append(s.req.Tenant, r)
}

func sameDestination(a, b *config.Host) bool {
	return a.Direct == b.Direct && a.HasAddress(b.User, b.Host, b.Port)
}
