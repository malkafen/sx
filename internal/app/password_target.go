package app

import (
	"slices"

	"github.com/malkafen/sx/internal/config"
)

// PasswordTarget identifies a login and, for an offer after SSH, the
// saved route that must still match before storing the password.
type PasswordTarget struct {
	Address string
	route   []*config.Host
}

// PasswordTarget reports whether the login used the route of the saved
// host. A one-time override may lead to a different server at the same address.
func (s *Session) PasswordTarget() (PasswordTarget, bool) {
	target := PasswordTarget{Address: s.PreparedAddress(), route: s.recorded}
	saved := s.recorded
	if s.addr != nil {
		if len(saved) == 0 || Addr(saved[0]) != target.Address {
			return PasswordTarget{}, false
		}
		// For a new address the chain starts with its first gateway.
		saved = saved[1:]
	}
	return target, slices.EqualFunc(s.chain, saved, func(used, stored *config.Host) bool {
		return (used.Name == "" || used.Name == stored.Name) && sameDestination(used, stored)
	})
}

// Matches checks an offer against the current inventory before prompting.
func (p PasswordTarget) Matches(tenant, host string) bool {
	f, err := config.LoadHosts(tenant)
	if err != nil || p.Address == "" {
		return false
	}
	h := f.Find(host)
	if h == nil {
		return false
	}
	resolved := f.ResolveHost(*h)
	return p.matches(f, host, Addr(&resolved))
}

func (p PasswordTarget) matches(f *config.HostsFile, host, addr string) bool {
	if p.Address != "" && p.Address != addr {
		return false
	}
	if p.route == nil {
		return true
	}
	current, err := f.Chain(host)
	return err == nil && slices.EqualFunc(p.route, current, sameListHop)
}
