package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// Prepare resolves a request into a session without running anything.
func Prepare(r Request) (*Session, error) {
	return PrepareContext(context.Background(), r)
}

// PrepareContext resolves a request for use with the same context in Run.
// After cancellation, still resolve the label and policy for the not_run result.
func PrepareContext(ctx context.Context, r Request) (*Session, error) {
	if r.Local {
		return &Session{req: localRequest(r.Tenant)}, nil
	}
	inventory, checked := r.selected, r.checked
	r.selected, r.checked = nil, nil
	s, err := prepare(r, inventory, func(aliases ...string) ([]string, error) {
		args, err := runner.BaseArgs(ctx, aliases...)
		if ctx.Err() != nil && err == ctx.Err() {
			return nil, nil
		}
		return args, err
	})
	if err == nil && checked != nil && !slices.EqualFunc(checked, s.listRoute(), sameListHop) {
		return nil, fmt.Errorf("host %q changed, select again", r.Target)
	}
	if err == nil && inventory != nil && len(s.aliases) != 0 {
		s.matched = inventory
	}
	return s, err
}

// Prepared is a host and its session, or the error that prevented preparation.
type Prepared struct {
	Host    string
	Session *Session
	Err     error
}

// PrepareGroup resolves each selected host once, in name order.
// Call snapshot once before using the sessions and its cleanup after all exit.
func PrepareGroup(t, preset string, sel Selection, command []string) (jobs []Prepared, snapshot func() (func(), error), err error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, nil, err
	}
	return prepareGroup(t, preset, sel, command, f)
}

// PrepareCopyGroup refreshes aliases and resolves uploads from the same inventory.
// Use the returned snapshot as for PrepareGroup.
func PrepareCopyGroup(ctx context.Context, t, preset string, sel Selection) ([]Prepared, func() (func(), error), error) {
	f, err := sshconfig.SyncTenant(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	return prepareGroup(t, preset, sel, nil, f)
}

func prepareGroup(t, preset string, sel Selection, command []string, f *config.HostsFile) (jobs []Prepared, snapshot func() (func(), error), err error) {
	names, err := sel.names(f, t)
	if err != nil {
		return nil, nil, err
	}
	var aliases []string
	args := append([]string{"--"}, command...)
	jobs = make([]Prepared, 0, len(names))
	for _, name := range names {
		s, err := prepare(Request{Tenant: t, Target: name, Preset: preset, Args: args}, f, nil)
		if s != nil {
			aliases = append(aliases, s.aliases...)
		}
		jobs = append(jobs, Prepared{Host: name, Session: s, Err: err})
	}
	snapshot = func() (func(), error) {
		path, remove, err := sshconfig.Snapshot(t, f, aliases...)
		if err != nil {
			return nil, err
		}
		for _, j := range jobs {
			if j.Session != nil {
				j.Session.base = []string{"-F", path}
			}
		}
		return remove, nil
	}
	return jobs, snapshot, nil
}

func prepare(r Request, f *config.HostsFile, baseArgs func(...string) ([]string, error)) (*Session, error) {
	if r.Target == "" {
		return nil, fmt.Errorf("nothing to connect to")
	}
	standalone := f == nil
	if standalone {
		var err error
		f, err = config.LoadHosts(r.Tenant)
		if err != nil {
			return nil, err
		}
	}
	opts, command := runner.SplitSSHArgs(r.Args)
	s := &Session{req: r, command: command, watch: runner.CanWatchAuth(opts)}

	extra, jump, err := s.prepareTarget(f, opts, standalone)
	if err != nil {
		return nil, err
	}
	if err := s.prepareChain(f, jump, baseArgs); err != nil {
		return nil, err
	}
	s.opts = append(s.opts, connectionOptions(r.Tenant, extra)...)
	if len(r.Groups) > 0 && s.Host != "" {
		s.groupTarget, _ = f.Chain(s.Host)
	}
	s.rules = policyRules(f, s)
	return s, nil
}

func (s *Session) prepareTarget(f *config.HostsFile, opts []string, standalone bool) (config.Preset, string, error) {
	preset, ok := f.Presets[s.req.Preset]
	if s.req.Preset != "" && !ok {
		return config.Preset{}, "", fmt.Errorf("unknown preset %q", s.req.Preset)
	}
	saved := f.Find(s.req.Target)
	if saved == nil {
		return s.prepareAddress(f, preset, opts)
	}
	if standalone && strings.EqualFold(s.req.Target, saved.Host) {
		s.matched = f
	}
	return s.prepareSaved(f, saved, preset, opts)
}

func (s *Session) prepareSaved(f *config.HostsFile, saved *config.Host, preset config.Preset, opts []string) (config.Preset, string, error) {
	s.Host, s.named = saved.Name, true
	var flags adhoc
	opts, err := flags.parseOptions(f, s.req.Tenant, opts)
	if err != nil {
		return config.Preset{}, "", err
	}
	s.foreign = flags.foreign
	s.literal, s.keyHops, s.aliases = flags.literal, flags.keyHops, flags.aliases
	extra := flags.missing(preset)
	base := f.ResolveHost(*saved)
	s.recorded, _ = f.Chain(saved.Name)
	h := flags.rawHost().Settings().Apply(extra.Apply(base))
	if !base.HasAddress(h.User, h.Host, h.Port) {
		if _, ok := base.Options["PreferredAuthentications"]; base.IsPassword() && !ok {
			opts = append(opts, "-o", "PreferredAuthentications=publickey,keyboard-interactive,password")
		}
		h.Auth = "key"
		s.changedLogin = true
	}
	s.chain = append([]*config.Host{&h}, flags.jumps...)
	s.opts = opts
	return extra, h.Jump, nil
}

func (s *Session) prepareAddress(f *config.HostsFile, preset config.Preset, opts []string) (config.Preset, string, error) {
	r := s.req
	if strings.HasPrefix(r.Target, "-") {
		return config.Preset{}, "", fmt.Errorf("invalid target %q", r.Target)
	}
	if r.SavedOnly {
		return config.Preset{}, "", &MissingHostError{r.Target, r.Tenant}
	}
	a, rest, err := parseAdhoc(f, r.Tenant, r.Target, opts)
	if err != nil {
		return config.Preset{}, "", err
	}
	a.preset = r.Preset
	if a.shouldBypassGateway(f, preset) {
		a.direct = true
	}
	s.opts = rest
	if c := findCompatible(f, a); c != nil {
		s.matched = f
		s.recorded, _ = f.Chain(c.Name)
		s.Host = c.Name
		if r.Name != "" && r.Name != c.Name {
			s.Existing = c.Name
		}
		s.chain = []*config.Host{c}
		return config.Preset{}, c.Jump, nil
	}
	s.foreign = a.foreign
	s.addr = a
	s.keyHops = a.keyHops
	s.aliases = a.aliases
	s.chain, s.literal = a.jumps, append(a.literal, a.host)
	h := f.ResolveHost(a.rawHost())
	a.resolved = &h
	return a.missing(h.Settings()), h.Jump, nil
}

func (a *adhoc) shouldBypassGateway(f *config.HostsFile, preset config.Preset) bool {
	gw := f.Find(f.Defaults.Jump)
	return gw != nil && strings.EqualFold(gw.Host, a.host) && a.jump == "" && a.foreignJmp == "" && preset.Jump == ""
}

func (s *Session) prepareChain(f *config.HostsFile, jump string, baseArgs func(...string) ([]string, error)) error {
	if jump != "" {
		chain, err := f.Chain(jump)
		if err != nil {
			return err
		}
		for _, hop := range chain {
			s.aliases = append(s.aliases, config.Alias(s.req.Tenant, hop.Name))
			if hop.Name == s.Host {
				return fmt.Errorf("host %s: jump loop via %s", s.Host, jump)
			}
		}
		s.chain = append(s.chain, chain...)
	}
	if s.Host != "" {
		s.aliases = append(s.aliases, s.dest())
	}
	if err := s.checkLiteralConflicts(); err != nil {
		return err
	}
	if baseArgs != nil && len(s.aliases) > 0 {
		if s.usesJump() {
			s.matched = f
		}
		var err error
		s.base, err = baseArgs(s.aliases...)
		return err
	}
	return nil
}

func (s *Session) usesJump() bool {
	// Only a saved destination is part of the chain.
	return len(s.chain) > 1 || s.addr != nil && len(s.chain) > 0
}

func (s *Session) checkLiteralConflicts() error {
	for _, literal := range s.literal {
		for _, alias := range s.aliases {
			if strings.EqualFold(literal, alias) {
				return fmt.Errorf("address %s conflicts with a route alias", literal)
			}
		}
	}
	return nil
}
