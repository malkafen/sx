package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// SaveAddress saves a new address right after the Authed event, so that a
// long session does not wait for its end. It returns the new host name, or
// "" when nothing was saved (a saved host, or a login that could only be
// judged by the exit code; Finish handles those).
func (s *Session) SaveAddress() (string, error) {
	if s.immediate {
		return "", nil
	}
	if s.Host != "" || s.addr == nil {
		return "", s.applyGroups()
	}
	name, err := s.save()
	if s.Host != "" { // another sx saved the address during the login
		return "", err
	}
	if !ok(err) {
		return "", fmt.Errorf("connected, but not saved: %w", err)
	}
	s.Host = name
	return name, err
}

func (s *Session) save() (string, error) {
	for _, path := range s.addr.identities {
		if err := config.ValidateStoredIdentity(path); err != nil {
			return "", err
		}
	}
	var name string
	err := locked(func() error {
		var err error
		name, err = s.saveLocked()
		return err
	})
	return name, err
}

func (s *Session) saveLocked() (string, error) {
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return "", err
	}
	if err := s.checkPreparedAddress(f); err != nil {
		return "", err
	}
	a := s.addr
	if c := findCompatible(f, a); c != nil {
		return s.reuseAddress(f, c)
	}
	base := s.req.Name
	if base == "" {
		base = defaultHostName(a.host, a.port)
	}
	jump, jumpSaved, warn := a.saveJump(f)
	h := a.rawHost()
	h.Name, h.Jump, h.Groups = f.FreeName(base), jump, slices.Clone(s.req.Groups)
	h.Direct = a.direct
	if warn != nil && f.ResolveHost(h).Jump != "" {
		return "", fmt.Errorf("cannot save address with a different gateway")
	}
	f.Hosts = append(f.Hosts, h)
	err = saveHosts(s.req.Tenant, f)
	if !ok(err) {
		return "", err
	}
	s.recorded, _ = f.Chain(h.Name)
	s.saved, s.grouped, s.Result.JumpSaved = true, true, jumpSaved
	if err != nil {
		return h.Name, err
	}
	return h.Name, warn
}

func (s *Session) reuseAddress(f *config.HostsFile, c *config.Host) (string, error) {
	if c.Jump != s.addr.resolved.Jump || c.Direct != s.addr.resolved.Direct {
		return "", fmt.Errorf("connection route changed")
	}
	s.recorded, _ = f.Chain(c.Name)
	s.Host = c.Name
	if s.req.Name != "" && s.req.Name != c.Name {
		s.Existing = c.Name
	}
	return c.Name, s.applyGroupsLocked()
}

func (s *Session) checkPreparedAddress(f *config.HostsFile) error {
	a := s.addr
	current := f.ResolveHost(a.rawHost())
	if !sameListHop(a.resolved, &current) {
		return fmt.Errorf("connection settings changed")
	}
	if a.foreignJmp != "" {
		if len(a.aliases) > 0 && !strings.Contains(a.foreignJmp, ",") {
			return fmt.Errorf("cannot store jump alias %q as an address", a.foreignJmp)
		}
		return nil
	}
	if len(s.chain) == 0 {
		return nil
	}
	chain, err := f.Chain(current.Jump)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(s.chain, chain, sameListHop) {
		return fmt.Errorf("jump %q changed", current.Jump)
	}
	return nil
}

// applyGroups adds the requested groups to the saved host s.Host, once.
func (s *Session) applyGroups() error {
	return locked(s.applyGroupsLocked)
}

func (s *Session) applyGroupsLocked() error {
	if len(s.req.Groups) == 0 || s.grouped || s.Host == "" {
		return nil
	}
	s.grouped = true
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return fmt.Errorf("groups not added: %w", err)
	}
	h := f.Find(s.Host)
	if h == nil {
		return nil
	}
	if !s.sameGroupTarget(f) {
		return &Warning{fmt.Errorf("groups not added: host %s changed", s.Host)}
	}
	var added []string
	if h.Groups, added = addGroups(h.Groups, s.req.Groups); len(added) == 0 {
		return nil
	}
	err = saveHosts(s.req.Tenant, f)
	if !ok(err) {
		return fmt.Errorf("groups not added: %w", err)
	}
	s.Result.GroupsAdded = added
	return err
}

func (a *adhoc) saveJump(f *config.HostsFile) (jump, saved string, warn error) {
	if a.jump != "" || a.foreignJmp == "" {
		return a.jump, "", nil
	}
	name, err := saveForeignJump(f, a.foreignJmp)
	if err != nil {
		return "", "", &Warning{fmt.Errorf("jump %s not saved: add it as a host and set it with ctrl+e", a.foreignJmp)}
	}
	return name, name, nil
}

// saveForeignJump saves raw (a -J value that parseAdhoc could not resolve
// to a saved host) as a new host and returns its name. It fails for
// anything config.ParseAddress cannot parse as a single [user@]host[:port],
// in particular a multi-hop "a,b" jump list.
func saveForeignJump(f *config.HostsFile, raw string) (string, error) {
	h, ok := parseJumpAddr(raw)
	if !ok {
		return "", fmt.Errorf("invalid jump address %q", raw)
	}
	h.Name = f.FreeName(defaultHostName(h.Host, h.Port))
	// A raw -J hop did not inherit the target tenant's connection settings.
	h.NoDefaults = true
	if err := h.Validate(); err != nil {
		return "", err
	}
	f.Hosts = append(f.Hosts, h)
	return h.Name, nil
}

func defaultHostName(host string, port int) string {
	if port == 0 || port == 22 {
		return host
	}
	return host + "-" + strconv.Itoa(port)
}

// A private address can identify different machines behind different jumps.
func (s *Session) sameGroupTarget(f *config.HostsFile) bool {
	if s.addr != nil {
		return true
	}
	current, err := f.Chain(s.Host)
	return err == nil && slices.EqualFunc(s.groupTarget, current, func(a, b *config.Host) bool {
		return a.HasAddress(b.User, b.Host, b.Port)
	})
}
