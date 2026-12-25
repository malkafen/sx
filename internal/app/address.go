package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
)

type adhoc struct {
	preset     string
	direct     bool
	user, host string
	port       int
	dest       string // ssh destination: [user@]host, no port or brackets
	identities []string
	jump       string         // tenant host name
	foreignJmp string         // raw -J value that is not a tenant host
	jumps      []*config.Host // resolved foreignJmp, nearest to the target first
	literal    []string       // hosts of foreignJmp that ssh gets as addresses
}

// parseAdhoc parses an address and the -l/-p/-i/-J options. A -J naming a
// tenant host, or a saved host at the same address as a foreign one, is
// rewritten to its alias in the returned options.
func parseAdhoc(f *config.HostsFile, t, target string, opts []string) (*adhoc, []string, error) {
	user, host, port, err := config.ParseAddress(target)
	if err != nil {
		return nil, nil, err
	}
	a := &adhoc{user: user, host: host, dest: host}
	if user != "" {
		a.dest = user + "@" + host
	}
	out, err := a.parseOptions(f, t, opts)
	if err != nil {
		return nil, nil, err
	}
	// ssh does not split host:port, so the address port goes to -p; an
	// explicit -p wins, as -l wins over user@.
	if port != 0 && a.port == 0 {
		a.port = port
		out = append([]string{"-p", strconv.Itoa(port)}, out...)
	}
	probe := config.Host{Name: "probe", Host: a.host, User: a.user, Port: a.port}
	if err := probe.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%s: %s", target, strings.TrimPrefix(err.Error(), "host probe: "))
	}
	return a, out, nil
}

// findCompatible returns a saved host with the same user, host and port whose
// key and jump do not contradict the request.
func findCompatible(f *config.HostsFile, a *adhoc) *config.Host {
	if a.foreignJmp != "" {
		return nil
	}
	want := f.ResolveHost(a.rawHost())
	for i := range f.Hosts {
		h := f.ResolveHost(f.Hosts[i])
		if a.preset != "" && a.preset != h.Preset {
			continue
		}
		if !h.HasAddress(want.User, a.host, want.Port) {
			continue
		}
		if want.Identity != "" && paths.Expand(want.Identity) != paths.Expand(h.Identity) {
			continue
		}
		if (want.Direct || want.Jump != "") && (want.Jump != h.Jump || want.Direct != h.Direct) {
			continue
		}
		return &h
	}
	return nil
}

func jumpHost(f *config.HostsFile, t, raw string, addr config.Host) (*config.HostsFile, string, config.Host) {
	if h := f.Find(raw); h != nil {
		return f, t, f.ResolveHost(*h)
	}
	tenant, name, ok := strings.Cut(strings.TrimPrefix(addr.Host, "_"), ".")
	if ok && config.ValidateTenant(tenant) == nil && config.Alias(tenant, name) == addr.Host {
		hosts := f
		if tenant != t {
			// Like ssh_config generation, omit broken tenants.
			hosts, _ = config.LoadHosts(tenant)
		}
		if hosts != nil {
			if h := hosts.Find(name); h != nil {
				return hosts, tenant, hosts.ResolveHost(*h)
			}
		}
	}
	for _, saved := range f.Hosts {
		if h := f.ResolveHost(saved); h.HasAddress(addr.User, addr.Host, addr.Port) {
			return f, t, h
		}
	}
	return f, t, addr
}

func (a *adhoc) parseJump(f *config.HostsFile, t, val string) (string, error) {
	hops := strings.Split(val, ",")
	for i, raw := range slices.Backward(hops) {
		if i == 0 && raw == "none" && f.Find(raw) == nil {
			if len(hops) == 1 {
				a.direct = true
				return val, nil
			}
			continue
		}
		user, host, port, err := config.ParseAddress(raw)
		if err != nil {
			return "", fmt.Errorf("invalid jump %q", raw)
		}
		hosts, tenant, base := jumpHost(f, t, raw, config.Host{Host: host, User: user, Port: port})
		if base.Name == "" {
			a.literal = append(a.literal, host)
			a.jumps = append(a.jumps, &base)
			if port == 0 && strings.Contains(host, ":") {
				hops[i] = Addr(&base)
			}
			continue
		}
		h := config.Preset{User: user, Port: port}.Apply(base)
		if !base.HasAddress(h.User, h.Host, h.Port) {
			h.Auth = "key"
		} else {
			hops[i] = config.Alias(tenant, h.Name)
			if len(hops) == 1 && tenant == t {
				a.jump = h.Name
				return hops[i], nil
			}
		}
		chain := []*config.Host{&h}
		// OpenSSH supplies the preceding hops as -J to every hop except the first.
		if i == 0 && h.Jump != "" {
			inherited, err := hosts.Chain(h.Jump)
			if err != nil {
				return "", err
			}
			chain = append(chain, inherited...)
		}
		if tenant != t {
			// Vault lookups use names in the selected tenant only.
			for _, hop := range chain {
				hop.Name = config.Alias(tenant, hop.Name)
				hop.Auth = "key"
			}
		}
		a.jumps = append(a.jumps, chain...)
	}
	a.foreignJmp = val
	return strings.Join(hops, ","), nil
}

func (a *adhoc) parseOptions(f *config.HostsFile, t string, opts []string) ([]string, error) {
	out := make([]string, 0, len(opts)+2)
	loginSet := false
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		j := runner.ArgOption(o)
		if j == 0 {
			out = append(out, o)
			continue
		}
		start := i
		flag, val := o[j], o[j+1:]
		if val == "" && i+1 < len(opts) {
			i++
			val = opts[i]
		}
		if flag == 'o' {
			k, _, _ := strings.Cut(val, "=")
			k, _, _ = strings.Cut(strings.TrimSpace(k), " ")
			if _, ok := config.CanonicalOption(k); !ok {
				return nil, fmt.Errorf("ssh option %q is not allowed", k)
			}
		}
		if strings.IndexByte("lpiJ", flag) < 0 {
			out = append(out, opts[start:i+1]...)
			continue
		}
		if val == "" {
			return nil, fmt.Errorf("option -%c needs a value", flag)
		}
		if j > 1 {
			out = append(out, o[:j])
		}
		// OpenSSH uses the first -l and -p, overriding user@host:port.
		switch flag {
		case 'l':
			if !loginSet {
				a.user, loginSet = val, true
			}
		case 'p':
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				return nil, fmt.Errorf("invalid port %q", val)
			}
			if a.port == 0 {
				a.port = p
			}
		case 'i':
			a.identities = append(a.identities, val)
		case 'J':
			if a.jump != "" || a.foreignJmp != "" || a.direct {
				return nil, fmt.Errorf("use -J once")
			}
			var err error
			val, err = a.parseJump(f, t, val)
			if err != nil {
				return nil, err
			}
		}
		if flag == 'J' && i == start {
			out = append(out, "-J"+val)
		} else {
			out = append(out, "-"+string(flag), val)
		}
	}
	return out, nil
}

// parseJumpAddr parses raw as a single [user@]host[:port] jump address,
// rejecting a multi-hop "a,b" list and anything config.ParseAddress rejects.
func parseJumpAddr(raw string) (user, host string, port int, ok bool) {
	if strings.Contains(raw, ",") {
		return "", "", 0, false
	}
	user, host, port, err := config.ParseAddress(raw)
	return user, host, port, err == nil
}
