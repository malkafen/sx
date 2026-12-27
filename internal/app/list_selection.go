package app

import (
	"fmt"
	"maps"
	"slices"

	"github.com/malkafen/sx/internal/config"
)

// PinList checks every selected host and its jumps against the displayed
// inventory before the first login. Requests share this snapshot while queued.
// On a route conflict it returns the checked inventory for refreshing the list.
func PinList(reqs []Request, displayed *config.HostsFile) (*config.HostsFile, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	tenant := reqs[0].Tenant
	f, err := config.LoadHosts(tenant)
	if err != nil {
		return nil, err
	}
	if displayed == nil {
		displayed = &config.HostsFile{}
	}
	for _, r := range reqs {
		if r.Tenant != tenant {
			return nil, fmt.Errorf("invalid host list selection")
		}
		if changed, err := checkListRoute(r, displayed, f); err != nil {
			return changed, err
		}
	}
	for i := range reqs {
		reqs[i].selected = f
	}
	return nil, nil
}

func checkListRoute(r Request, displayed, current *config.HostsFile) (*config.HostsFile, error) {
	known := displayed.Find(r.Target) != nil
	saved := current.Find(r.Target) != nil
	if !saved && (known || r.SavedOnly) {
		return current, &MissingHostError{r.Target, r.Tenant}
	}
	old, oldErr := listRoute(r, displayed)
	now, err := listRoute(r, current)
	if err != nil && oldErr != nil {
		return nil, err
	}
	if known != saved || oldErr != nil || err != nil || !slices.EqualFunc(old, now, sameListHop) {
		return current, fmt.Errorf("host %q changed, select again", r.Target)
	}
	return nil, nil
}

func listRoute(r Request, f *config.HostsFile) ([]*config.Host, error) {
	if r.SavedOnly {
		return f.Chain(r.Target)
	}
	s, err := prepare(r, f, nil)
	if err != nil {
		return nil, err
	}
	if s.addr != nil {
		h := f.ResolveHost(s.addr.rawHost())
		return append([]*config.Host{&h}, s.chain...), nil
	}
	return s.chain, nil
}

func sameListHop(a, b *config.Host) bool {
	return a.Name == b.Name && a.Host == b.Host && a.Settings() == b.Settings() &&
		a.Auth == b.Auth && maps.Equal(a.Options, b.Options)
}
