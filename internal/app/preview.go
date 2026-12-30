package app

import (
	"fmt"
	"slices"

	"github.com/malkafen/sx/internal/config"
)

// Hop contains the non-secret route settings supplied by sx for one host.
type Hop struct {
	Name   string `json:"name,omitempty"`
	Host   string `json:"host"`
	User   string `json:"user"`
	Port   int    `json:"port"`
	Preset string `json:"preset,omitempty"`
}

// Route describes a destination and its gateways in connection order.
type Route struct {
	Hop
	Override   string `json:"override,omitempty"`
	Jumps      []Hop  `json:"jumps"`
	NeedsVault bool   `json:"needs_vault"`
}

func hop(h config.Host) Hop {
	if h.Port == 0 {
		h.Port = 22
	}
	return Hop{Name: h.Name, Host: h.Host, User: h.User, Port: h.Port, Preset: h.Preset}
}

// Preview resolves a target or groups without syncing SSH configuration,
// invoking OpenSSH or reading credentials. It fails when the policy forbids
// the run; script is as for CheckRun.
func Preview(r Request, sel Selection, script bool) ([]Route, error) {
	f, err := config.LoadHosts(r.Tenant)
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
	routes := make([]Route, 0, len(names))
	sessions := make([]*Session, 0, len(names))
	for _, name := range names {
		r.Target = name
		s, err := prepare(r, f, nil)
		if err != nil {
			if sel.Active() {
				err = fmt.Errorf("%s: %w", name, err)
			}
			return nil, err
		}
		sessions = append(sessions, s)
		routes = append(routes, s.previewRoute(f))
	}
	if err := CheckRun(sessions, script); err != nil {
		return nil, err
	}
	return routes, nil
}

func (s *Session) previewRoute(f *config.HostsFile) Route {
	route := Route{NeedsVault: s.NeedsVault(), Jumps: []Hop{}}
	chain := s.chain
	if s.addr != nil {
		route.Hop = hop(f.ResolveHost(s.addr.rawHost()))
	} else {
		route.Hop = hop(*chain[0])
		chain = chain[1:]
		if s.named {
			route.Override = s.req.Preset
		}
	}
	for _, h := range slices.Backward(chain) {
		route.Jumps = append(route.Jumps, hop(*h))
	}
	return route
}
