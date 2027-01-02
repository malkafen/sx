package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// LoadHostList allows a missing hosts file only on first use in an
// existing tenant. A nil result without an error means no file yet.
func LoadHostList(tenant string, previous *config.HostsFile) (*config.HostsFile, error) {
	if previous != nil {
		return config.LoadExistingHosts(tenant)
	}
	settings, err := LoadSettings(tenant)
	if err != nil || settings.missing {
		return nil, err
	}
	return settings.HostsFile, nil
}

// AddHostToList adds h to the current inventory. It may create hosts.yaml
// only if the displayed list started without it and the tenant still exists.
func AddHostToList(tenant string, h config.Host, displayed *config.HostsFile) error {
	return editHostList(tenant, displayed, func(f *config.HostsFile) error {
		return appendHost(tenant, f, h)
	})
}

func editHostList(tenant string, displayed *config.HostsFile, fn func(*config.HostsFile) error) error {
	return locked(func() error {
		current, err := LoadSettings(tenant)
		if err != nil {
			return err
		}
		if displayed != nil && current.missing {
			return fmt.Errorf("inventory removed, restore hosts.yaml")
		}
		return applyHostEdit(tenant, current.HostsFile, fn)
	})
}

// PinList checks every selected host and its jumps against the displayed
// inventory before the first login. Requests share this snapshot while queued.
// A nil displayed inventory permits a first login without a hosts file.
// On a route conflict it returns the checked inventory for refreshing the list.
func PinList(reqs []Request, displayed *config.HostsFile) (*config.HostsFile, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	tenant := reqs[0].Tenant
	f, err := LoadHostList(tenant, displayed)
	if err != nil {
		return nil, err
	}
	if displayed == nil {
		displayed = &config.HostsFile{}
	}
	if f == nil {
		f = &config.HostsFile{Version: 1}
	}
	selected := slices.Clone(reqs)
	for i := range selected {
		r := &selected[i]
		if r.Tenant != tenant {
			return nil, fmt.Errorf("invalid host list selection")
		}
		if changed, err := checkListRoute(r, displayed, f); err != nil {
			return changed, err
		}
		r.selected = f
	}
	copy(reqs, selected)
	return nil, nil
}

func checkListRoute(r *Request, displayed, current *config.HostsFile) (*config.HostsFile, error) {
	known := displayed.Find(r.Target) != nil
	saved := current.Find(r.Target) != nil
	if !saved && (known || r.SavedOnly) {
		return current, &MissingHostError{r.Target, r.Tenant}
	}
	old, oldErr := listRoute(*r, displayed)
	now, err := listRoute(*r, current)
	if err != nil && oldErr != nil {
		return nil, err
	}
	if known != saved || oldErr != nil || err != nil || !slices.EqualFunc(old, now, sameListHop) {
		return current, fmt.Errorf("host %q changed, select again", r.Target)
	}
	r.checked = now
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
	return s.listRoute(), nil
}

func (s *Session) listRoute() []*config.Host {
	route := slices.Clip(s.chain)
	if s.addr != nil {
		route = append([]*config.Host{s.addr.resolved}, route...)
	}
	// The vault chain uses key authentication for foreign hops. Compare the
	// actual alias settings as well, before any login overrides.
	for _, alias := range s.aliases {
		tenant, name, _ := strings.Cut(strings.TrimPrefix(alias, "_"), ".")
		if hosts := s.foreign[tenant]; hosts != nil {
			hop := hosts.ResolveHost(*hosts.Find(name))
			route = append(route, &hop)
		}
	}
	return route
}

func sameListHop(a, b *config.Host) bool {
	return a.Name == b.Name && a.Host == b.Host && a.Settings() == b.Settings() &&
		a.Auth == b.Auth && maps.Equal(a.Options, b.Options)
}
