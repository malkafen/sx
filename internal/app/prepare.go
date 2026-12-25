package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// Prepare resolves a request into a session without running anything.
func Prepare(r Request) (*Session, error) {
	if r.Local {
		return &Session{req: localRequest(r.Tenant)}, nil
	}
	return prepare(r, nil, runner.BaseArgs)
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
	names, err := sel.names(f, t)
	if err != nil {
		return nil, nil, err
	}
	baseArgs := func() ([]string, error) { return nil, nil }
	args := append([]string{"--"}, command...)
	jobs = make([]Prepared, 0, len(names))
	for _, name := range names {
		s, err := prepare(Request{Tenant: t, Target: name, Preset: preset, Args: args}, f, baseArgs)
		jobs = append(jobs, Prepared{Host: name, Session: s, Err: err})
	}
	snapshot = func() (func(), error) {
		path, remove, err := sshconfig.Snapshot(t, f)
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

func prepare(r Request, f *config.HostsFile, baseArgs func() ([]string, error)) (*Session, error) {
	if r.Target == "" {
		return nil, fmt.Errorf("nothing to connect to")
	}
	var err error
	if f == nil {
		f, err = config.LoadHosts(r.Tenant)
		if err != nil {
			return nil, err
		}
	}
	opts, command := runner.SplitSSHArgs(r.Args)
	s := &Session{req: r, command: command, watch: runner.CanWatchAuth(opts)}

	preset, ok := f.Presets[r.Preset]
	if r.Preset != "" && !ok {
		return nil, fmt.Errorf("unknown preset %q", r.Preset)
	}
	var extra config.Preset
	var jump string
	saved := f.Find(r.Target)
	if saved == nil && strings.HasPrefix(r.Target, "-") {
		return nil, fmt.Errorf("invalid target %q", r.Target)
	}
	if saved == nil && r.SavedOnly {
		return nil, &MissingHostError{r.Target, r.Tenant}
	}
	if saved != nil {
		s.Host, s.named = saved.Name, true
		var flags adhoc
		opts, err = flags.parseOptions(f, r.Tenant, opts)
		if err != nil {
			return nil, err
		}
		s.literal = flags.literal
		extra = flags.missing(preset)
		base := f.ResolveHost(*saved)
		h := flags.rawHost().Settings().Apply(extra.Apply(base))
		if !base.HasAddress(h.User, h.Host, h.Port) {
			if _, ok := base.Options["PreferredAuthentications"]; base.IsPassword() && !ok {
				opts = append(opts, "-o", "PreferredAuthentications=publickey,keyboard-interactive,password")
			}
			h.Auth = "key"
			s.changedLogin = true
		}
		s.chain = append([]*config.Host{&h}, flags.jumps...)
		jump = h.Jump
	} else {
		a, rest, err := parseAdhoc(f, r.Tenant, r.Target, opts)
		if err != nil {
			return nil, err
		}
		a.preset = r.Preset
		if gw := f.Find(f.Defaults.Jump); gw != nil && strings.EqualFold(gw.Host, a.host) && a.jump == "" && a.foreignJmp == "" && preset.Jump == "" {
			a.direct = true
		}
		opts = rest
		if c := findCompatible(f, a); c != nil {
			s.Host = c.Name
			if r.Name != "" && r.Name != c.Name {
				s.Existing = c.Name
			}
			s.chain = []*config.Host{c}
			jump = c.Jump
		} else {
			s.addr = a
			s.chain, s.literal = a.jumps, append(a.literal, a.host)
			h := f.ResolveHost(a.rawHost())
			jump = h.Jump
			extra = a.missing(h.Settings())
		}
	}
	if jump != "" {
		chain, err := f.Chain(jump)
		if err != nil {
			return nil, err
		}
		for _, hop := range chain {
			if hop.Name == s.Host {
				return nil, fmt.Errorf("host %s: jump loop via %s", s.Host, jump)
			}
		}
		s.chain = append(s.chain, chain...)
	}
	if slices.ContainsFunc(s.chain, func(h *config.Host) bool { return h.Name != "" }) {
		if s.base, err = baseArgs(); err != nil {
			return nil, err
		}
	}
	s.opts = append(opts, connectionOptions(r.Tenant, extra)...)
	s.rules = policyRules(f, s)
	return s, nil
}
