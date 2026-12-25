package app

import (
	"fmt"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// PolicyError is a run or a copy the policy of the tenant forbids.
type PolicyError struct {
	Host, Rule, Reason string
}

func (e *PolicyError) Error() string {
	return fmt.Sprintf("%s: denied by policy: %s %s", e.Host, e.Rule, e.Reason)
}

// CheckRun applies the policy to all sessions of one run; call it before any
// of them starts. script tells that the command reads a script from stdin,
// which no pattern can match.
func CheckRun(sessions []*Session, script bool) error {
	for _, s := range sessions {
		for _, r := range s.rules {
			if why := r.DenyRun(s.command, script, len(sessions)); why != "" {
				return &PolicyError{s.Label(), r.Label(), why}
			}
		}
	}
	return nil
}

// CheckCopy applies the policy to a copy to (upload) or from path on the
// session's host.
func (s *Session) CheckCopy(upload bool, path string) error {
	for _, r := range s.rules {
		if why := r.DenyCopy(upload, path); why != "" {
			return &PolicyError{s.Label(), r.Label(), why}
		}
	}
	return nil
}

// policyRules collects the rules for the destination of s. A destination given
// by address, a saved host named by its address, or one with another login or
// port also gets the rules of every saved host at that address, whatever the
// user. user@name counts as that saved host on any port: ssh may resolve the
// name or its alias through DNS or ssh_config.
func policyRules(f *config.HostsFile, s *Session) []config.ScopedRule {
	if f.Policy == nil {
		return nil
	}
	var h config.Host
	if s.addr != nil {
		h = f.ResolveHost(s.addr.rawHost())
	} else {
		h = *s.chain[0]
	}
	rules := f.RulesFor(h)
	if s.named && !s.changedLogin && !strings.EqualFold(h.Name, h.Host) {
		return rules
	}
	return appendAddressRules(rules, f, s.req.Tenant, h)
}

func appendAddressRules(rules []config.ScopedRule, f *config.HostsFile, tenant string, h config.Host) []config.ScopedRule {
	short, qualified := policyAliases(f, tenant, h.Host)
	lower := strings.ToLower(h.Host)
	matches := func(alias string, exact *config.Host, address string) bool {
		if !strings.EqualFold(h.Host, alias) {
			return false
		}
		// CanonicalizeHostname and Match final can make ssh match again in lower case.
		return exact == nil || alias == h.Host || alias == lower || strings.EqualFold(exact.Host, address)
	}
	for _, saved := range f.Hosts {
		at := f.ResolveHost(saved)
		same := at.HasAddress(at.User, h.Host, h.Port) ||
			matches(at.Name, short, at.Host) ||
			matches(config.Alias(tenant, at.Name), qualified, at.Host)
		if at.Name != h.Name && same {
			rules = append(rules, f.RulesFor(at)...)
		}
	}
	return rules
}

func policyAliases(f *config.HostsFile, tenant, host string) (*config.Host, *config.Host) {
	short := f.Find(host)
	var qualified *config.Host
	if name, ok := strings.CutPrefix(host, tenant+"."); ok {
		qualified = f.Find(name)
	}
	return short, qualified
}
