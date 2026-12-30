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
	resolved   *config.Host
	preset     string
	direct     bool
	user, host string
	port       int
	dest       string // ssh destination: [user@]host, no port or brackets
	identities []string
	foreign    map[string]*config.HostsFile
	jump       string         // tenant host name
	foreignJmp string         // raw -J value that is not a tenant host
	jumps      []*config.Host // resolved foreignJmp, nearest to the target first
	keyHops    []string
	aliases    []string // qualified names used in the jump chain
	literal    []string // hosts of foreignJmp that ssh gets as addresses
}

// parseAdhoc parses an address and the -l/-p/-i/-J options. A -J naming a
// tenant host, or a saved host at the same address as a foreign one, is
// rewritten to its alias in the returned options.
func parseAdhoc(f *config.HostsFile, t, target string, opts []string) (*adhoc, []string, error) {
	addr, err := config.ParseAddress(target)
	if err != nil {
		return nil, nil, err
	}
	a := &adhoc{user: addr.User, host: addr.Host, dest: addr.Host}
	if addr.User != "" {
		a.dest = addr.User + "@" + addr.Host
	}
	out, err := a.parseOptions(f, t, opts)
	if err != nil {
		return nil, nil, err
	}
	// ssh does not split host:port, so the address port goes to -p; an
	// explicit -p wins, as -l wins over user@.
	if addr.Port != 0 && a.port == 0 {
		a.port = addr.Port
		out = append([]string{"-p", strconv.Itoa(addr.Port)}, out...)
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
		if a.compatible(&want, &h) {
			return &h
		}
	}
	return nil
}

func (a *adhoc) compatible(want, h *config.Host) bool {
	if a.preset != "" && a.preset != h.Preset {
		return false
	}
	if !h.HasAddress(want.User, a.host, want.Port) {
		return false
	}
	if want.Identity != "" && paths.Expand(want.Identity) != paths.Expand(h.Identity) {
		return false
	}
	if (want.Direct || want.Jump != "") && (want.Jump != h.Jump || want.Direct != h.Direct) {
		return false
	}
	return true
}

func (a *adhoc) jumpHost(f *config.HostsFile, t, raw string, addr config.Host) (*config.HostsFile, string, config.Host) {
	if h := f.Find(raw); h != nil {
		return f, t, f.ResolveHost(*h)
	}
	tenant, name, ok := strings.Cut(strings.TrimPrefix(addr.Host, "_"), ".")
	if ok && config.ValidateTenant(tenant) == nil && config.Alias(tenant, name) == addr.Host {
		hosts := a.jumpInventory(f, t, tenant)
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

func (a *adhoc) jumpInventory(f *config.HostsFile, current, tenant string) *config.HostsFile {
	if tenant == current {
		return f
	}
	if hosts := a.foreign[tenant]; hosts != nil {
		return hosts
	}
	// Like ssh_config generation, omit broken tenants.
	hosts, _ := config.LoadHosts(tenant)
	return hosts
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
		jump, err := a.parseHop(f, t, hops, i)
		if err != nil {
			return "", err
		}
		if jump != "" {
			a.jump = jump
			return hops[i], nil
		}
	}
	a.foreignJmp = val
	return strings.Join(hops, ","), nil
}

// parseHop resolves hops[i] into a.jumps and rewrites it to what ssh gets.
// jump is set instead when a host of the tenant t is the whole list.
func (a *adhoc) parseHop(f *config.HostsFile, t string, hops []string, i int) (jump string, err error) {
	raw := hops[i]
	addr, err := config.ParseAddress(raw)
	if err != nil {
		return "", fmt.Errorf("invalid jump %q", raw)
	}
	hosts, tenant, base := a.jumpHost(f, t, raw, addr)
	if base.Name == "" {
		a.literal = append(a.literal, addr.Host)
		a.jumps = append(a.jumps, &base)
		if addr.Port == 0 && strings.Contains(addr.Host, ":") {
			hops[i] = Addr(&base)
		}
		return "", nil
	}
	h := config.Preset{User: addr.User, Port: addr.Port}.Apply(base)
	if !base.HasAddress(h.User, h.Host, h.Port) {
		h.Auth = "key"
		a.jumpLogin(tenant, addr.User, base)
	} else {
		hops[i] = config.Alias(tenant, h.Name)
		if len(hops) == 1 && tenant == t {
			return h.Name, nil
		}
	}
	return "", a.appendHopChain(hosts, t, tenant, &h, i)
}

func (a *adhoc) jumpLogin(tenant, user string, base config.Host) {
	if _, explicit := base.Options["PreferredAuthentications"]; base.IsPassword() && !explicit {
		alias := config.Alias(tenant, base.Name)
		if user != "" && user != base.User {
			alias = user + "@" + alias
		}
		a.keyHops = append(a.keyHops, alias)
	}
}

func (a *adhoc) appendHopChain(hosts *config.HostsFile, t, tenant string, h *config.Host, i int) error {
	if tenant != t {
		if a.foreign == nil {
			a.foreign = make(map[string]*config.HostsFile)
		}
		a.foreign[tenant] = hosts
	}
	chain := []*config.Host{h}
	// OpenSSH supplies the preceding hops as -J to every hop except the first.
	if i == 0 && h.Jump != "" {
		inherited, err := hosts.Chain(h.Jump)
		if err != nil {
			return err
		}
		chain = append(chain, inherited...)
	}
	for _, hop := range chain {
		alias := config.Alias(tenant, hop.Name)
		a.aliases = append(a.aliases, alias)
		// Vault lookups use names in the selected tenant only.
		if tenant != t {
			hop.Name = alias
			hop.Auth = "key"
		}
	}
	a.jumps = append(a.jumps, chain...)
	return nil
}

func (a *adhoc) parseOptions(f *config.HostsFile, t string, opts []string) ([]string, error) {
	out := make([]string, 0, len(opts)+2)
	loginSet := false
	for i := 0; i < len(opts); i++ {
		start := i
		flag, val, prefix := readOption(opts, &i)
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
		if prefix != "" {
			out = append(out, prefix)
		}
		val, err := a.applyOption(f, t, flag, val, &loginSet)
		if err != nil {
			return nil, err
		}
		if flag == 'J' && i == start {
			out = append(out, "-J"+val)
		} else {
			out = append(out, "-"+string(flag), val)
		}
	}
	return out, nil
}

// readOption reads the option at opts[*i] and moves i to its last argument.
// prefix holds the flags glued before it, as -v in -vp; flag is 0 for an
// option without a value.
func readOption(opts []string, i *int) (flag byte, val, prefix string) {
	o := opts[*i]
	j := runner.ArgOption(o)
	if j == 0 {
		return 0, "", ""
	}
	flag, val = o[j], o[j+1:]
	if val == "" && *i+1 < len(opts) {
		*i++
		val = opts[*i]
	}
	if j > 1 {
		prefix = o[:j]
	}
	return flag, val, prefix
}

func (a *adhoc) applyOption(f *config.HostsFile, t string, flag byte, val string, loginSet *bool) (string, error) {
	// OpenSSH uses the first -l and -p, overriding user@host:port.
	switch flag {
	case 'l':
		if !*loginSet {
			a.user, *loginSet = val, true
		}
	case 'p':
		return val, a.applyPort(val)
	case 'i':
		a.identities = append(a.identities, val)
	case 'J':
		if a.jump != "" || a.foreignJmp != "" || a.direct {
			return "", fmt.Errorf("use -J once")
		}
		return a.parseJump(f, t, val)
	}
	return val, nil
}

func (a *adhoc) applyPort(val string) error {
	p, err := strconv.Atoi(val)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("invalid port %q", val)
	}
	if a.port == 0 {
		a.port = p
	}
	return nil
}

// parseJumpAddr parses raw as a single [user@]host[:port] jump address,
// rejecting a multi-hop "a,b" list and anything config.ParseAddress rejects.
func parseJumpAddr(raw string) (config.Host, bool) {
	if strings.Contains(raw, ",") {
		return config.Host{}, false
	}
	addr, err := config.ParseAddress(raw)
	return addr, err == nil
}
