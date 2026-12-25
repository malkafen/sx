package app

import (
	"fmt"
	"slices"
	"strings"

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
		s, err := prepare(r, f, func() ([]string, error) { return nil, nil })
		if err != nil {
			if sel.Active() {
				err = fmt.Errorf("%s: %w", name, err)
			}
			return nil, err
		}
		sessions = append(sessions, s)
		route := Route{NeedsVault: s.NeedsVault(), Jumps: []Hop{}}
		chain := s.chain
		if s.addr != nil {
			route.Hop = hop(f.ResolveHost(s.addr.rawHost()))
		} else {
			route.Hop = hop(*chain[0])
			chain = chain[1:]
			if s.named {
				route.Override = r.Preset
			}
		}
		for i := len(chain) - 1; i >= 0; i-- {
			route.Jumps = append(route.Jumps, hop(*chain[i]))
		}
		if s.rawJump != "" {
			for i, raw := range strings.Split(s.rawJump, ",") {
				if _, name := jumpAlias(f, r.Tenant, raw); name != "" {
					chain, err := f.Chain(name)
					if err != nil {
						return nil, err
					}
					if i > 0 {
						chain = chain[:1] // ssh reaches it through the previous hop
					}
					for _, h := range slices.Backward(chain) {
						route.Jumps = append(route.Jumps, hop(*h))
					}
					continue
				}
				user, host, port, ok := parseJumpAddr(raw)
				if !ok {
					return nil, fmt.Errorf("invalid jump %q", raw)
				}
				route.Jumps = append(route.Jumps, hop(config.Host{Host: host, User: user, Port: port}))
			}
		}
		routes = append(routes, route)
	}
	if err := CheckRun(sessions, script); err != nil {
		return nil, err
	}
	return routes, nil
}
