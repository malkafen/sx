package app

import (
	"context"
	"fmt"
	"path"
	"slices"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/sshconfig"
)

// CopyBatch shares one saved inventory, password lookup and SSH snapshot.
type CopyBatch struct {
	Sessions []*CopySession
	Need     []string
	tenant   string
	hosts    *config.HostsFile
}

// PrepareCopies resolves saved destinations only. Preview skips alias publication.
func PrepareCopies(ctx context.Context, r Request, sel Selection, preview bool) (*CopyBatch, error) {
	var f *config.HostsFile
	var err error
	if preview {
		f, err = config.LoadHosts(r.Tenant)
	} else {
		f, err = sshconfig.SyncTenant(ctx, r.Tenant)
	}
	if err != nil {
		return nil, err
	}
	names := []string{r.Target}
	if sel.Active() {
		names, err = sel.names(f, r.Tenant)
		if err != nil {
			return nil, err
		}
	}
	b := &CopyBatch{tenant: r.Tenant, hosts: f}
	for _, name := range names {
		req := Request{Tenant: r.Tenant, Preset: r.Preset, Target: name, SavedOnly: true}
		s, err := prepare(req, f, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		b.Sessions = append(b.Sessions, &CopySession{Session: s, hosts: f})
		if s.NeedsVault() {
			b.Need = append(b.Need, s.PasswordHosts()...)
		}
	}
	slices.Sort(b.Need)
	b.Need = slices.Compact(b.Need)
	return b, nil
}

// Check applies the copy and host count rules before any connection.
func (b *CopyBatch) Check(upload bool, remote string, staged bool) error {
	dir, _ := path.Split(remote)
	for _, s := range b.Sessions {
		if err := s.CheckCopy(upload, remote); err != nil {
			return err
		}
		// Staging and backup names are siblings of the destination. A
		// policy granting only one exact file cannot authorize those writes.
		if upload && staged {
			if err := s.CheckCopy(true, dir); err != nil {
				return err
			}
		}
		for _, r := range s.rules {
			if r.MaxHosts > 0 && len(b.Sessions) > r.MaxHosts {
				return &PolicyError{s.Label(), r.Label(), fmt.Sprintf("max_hosts %d", r.MaxHosts)}
			}
		}
	}
	return nil
}

// Passwords binds all requested credentials to the prepared inventory.
func (b *CopyBatch) Passwords(ctx context.Context, master string) (map[string]string, error) {
	return passwords(ctx, b.tenant, master, b.Need, b.hosts)
}

// Snapshot pins the SSH configuration. Call the returned cleanup after all transfers.
func (b *CopyBatch) Snapshot() (func(), error) {
	var aliases []string
	for _, s := range b.Sessions {
		aliases = append(aliases, s.aliases...)
	}
	name, remove, err := sshconfig.Snapshot(b.tenant, b.hosts, aliases...)
	if err != nil {
		return nil, err
	}
	for _, s := range b.Sessions {
		s.base = []string{"-F", name}
	}
	return remove, nil
}

// Route returns the saved connection settings without running ssh.
func (s *CopySession) Route() Route { return s.previewRoute(s.hosts) }
