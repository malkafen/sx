// Package app implements what the sx TUI does: connecting (with automatic
// saving), host and tenant management, the vault and setup helpers.
package app

import (
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sahilm/fuzzy"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/sshconfig"
)

// Warning is a non-fatal error: the main action succeeded.
type Warning struct{ Err error }

func (w *Warning) Error() string { return "warning: " + w.Err.Error() }
func (w *Warning) Unwrap() error { return w.Err }

// IsWarning reports whether err is only a warning.
func IsWarning(err error) bool {
	var w *Warning
	return errors.As(err, &w)
}

// ok reports whether the main action behind err succeeded.
func ok(err error) bool { return err == nil || IsWarning(err) }

// HostView is a host with usage info.
type HostView struct {
	config.Host
	Stored   config.Host
	Alias    string
	LastUsed time.Time // zero if never used
}

// Hosts returns the hosts of tenant t sorted by name, case-insensitively.
func Hosts(t string) ([]HostView, error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, err
	}
	return HostViews(t, f), nil
}

// HostViews resolves an inventory and sorts the hosts by name, case-insensitively.
func HostViews(t string, f *config.HostsFile) []HostView {
	last := history.Last(history.Read(t))
	out := make([]HostView, 0, len(f.Hosts))
	for _, h := range f.Hosts {
		out = append(out, HostView{Host: f.ResolveHost(h), Stored: h, Alias: config.Alias(t, h.Name), LastUsed: last[h.Name]})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Filter returns the hosts matching q by name, address, groups and note, the
// best match first; all hosts for an empty q. q matches fuzzily; if it has a
// word starting with ' (see ExactQuery), its words are matched separately and
// all of them must match: 'word as a case-insensitive substring, the others
// fuzzily.
func Filter(q string, hosts []HostView) []HostView {
	if q = strings.TrimSpace(q); q == "" {
		return hosts
	}
	src := make([]string, len(hosts))
	for i, h := range hosts {
		src[i] = h.Name + " " + Addr(&h.Host) + " " + strings.Join(h.Groups, " ") + " " + h.Note
	}
	var ms fuzzy.Matches
	if ExactQuery(q) {
		ms = findWords(strings.Fields(q), src)
	} else {
		ms = fuzzy.Find(q, src)
	}
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].Score > ms[j].Score })
	out := make([]HostView, len(ms))
	for i, x := range ms {
		out[i] = hosts[x.Index]
	}
	return out
}

// ExactQuery reports whether the filter q has a word starting with ', an
// exact word for Filter; such a line is never an address.
func ExactQuery(q string) bool {
	for _, w := range strings.Fields(q) {
		if strings.HasPrefix(w, "'") {
			return true
		}
	}
	return false
}

func findWords(words []string, src []string) fuzzy.Matches {
	ms := fuzzy.Matches{}
	for i, s := range src {
		low := strings.ToLower(s)
		m := fuzzy.Match{Str: s, Index: i}
		ok := true
		for _, w := range words {
			if exact, found := strings.CutPrefix(w, "'"); found {
				ok = strings.Contains(low, strings.ToLower(exact))
			} else if f := fuzzy.Find(w, []string{s}); len(f) > 0 {
				m.Score += f[0].Score
			} else {
				ok = false
			}
			if !ok {
				break
			}
		}
		if ok {
			ms = append(ms, m)
		}
	}
	return ms
}

// Addr formats [user@]host[:port] (port only if not 22).
func Addr(h *config.Host) string {
	s := h.Host
	if strings.Contains(s, ":") {
		s = "[" + s + "]"
	}
	if h.User != "" {
		s = h.User + "@" + s
	}
	if h.Port != 0 && h.Port != 22 {
		s += ":" + strconv.Itoa(h.Port)
	}
	return s
}

// saveHosts writes hosts.yaml and regenerates ssh_config.
func saveHosts(t string, f *config.HostsFile) error {
	if err := config.SaveHosts(t, f); err != nil {
		return err
	}
	if err := sshconfig.Regenerate(); err != nil {
		return &Warning{err}
	}
	return nil
}

// HostExists reports whether tenant t has a saved host name; an unreadable
// hosts.yaml counts as having it, connecting reports the error.
func HostExists(t, name string) bool {
	f, err := config.LoadHosts(t)
	return err != nil || f.Find(name) != nil
}

// AddHost adds a new host to tenant t without connecting.
func AddHost(t string, h config.Host) error {
	return editHosts(t, func(f *config.HostsFile) error {
		if f.Find(h.Name) != nil {
			return fmt.Errorf("host %q already exists in tenant %s", h.Name, t)
		}
		f.Hosts = append(f.Hosts, h)
		return nil
	})
}

// UpdateHost replaces the stored host original with h if it is unchanged.
// A rename also renames jump references and history. A stored password
// is moved separately (vault.go).
func UpdateHost(t string, original, h config.Host) error {
	old := original.Name
	err := editHosts(t, func(f *config.HostsFile) error {
		if prev := f.Find(old); prev != nil {
			if !sameHost(*prev, original) {
				return fmt.Errorf("host %q changed, reopen the form", old)
			}
			h.RequireBinding = prev.RequireBinding || (prev.IsPassword() && Addr(prev) != Addr(&h))
		}
		return f.Replace(old, h)
	})
	if ok(err) && h.Name != old {
		return historyResult(t, err, history.Rename(t, old, h.Name))
	}
	return err
}

// RemoveHost deletes a host and its history. Its stored password is dropped
// the next time the vault is written.
func RemoveHost(t, name string) error {
	err := editHosts(t, func(f *config.HostsFile) error {
		if users := f.UsedAsJump(name); len(users) > 0 {
			return fmt.Errorf("%s is the jump host of %s", name, strings.Join(users, ", "))
		}
		if !f.Remove(name) {
			return fmt.Errorf("host %q: %w", name, config.ErrNotFound)
		}
		return nil
	})
	if ok(err) {
		return historyResult(t, err, history.Forget(t, name))
	}
	return err
}

// CopyName returns a free name for a copy of host name.
func CopyName(t, name string) string {
	f, err := config.LoadHosts(t)
	if err != nil {
		return name + "-2"
	}
	return f.FreeName(name)
}

// SetAuth sets the auth method of a host.
func SetAuth(t, name, auth string) error {
	return editHosts(t, func(f *config.HostsFile) error {
		h := f.Find(name)
		if h == nil {
			return fmt.Errorf("host %q: %w", name, config.ErrNotFound)
		}
		if h.Auth == auth && !h.RequireBinding {
			return errNoChange
		}
		h.Auth = auth
		h.RequireBinding = false
		return nil
	})
}

// ExplicitAddress reports an IP literal or a target with a login or port.
func ExplicitAddress(q string) bool {
	return strings.ContainsAny(q, "@:") || net.ParseIP(q) != nil
}

// Suggestions returns similar names for the TUI when a startup target is missing.
func Suggestions(q, name string, hosts []HostView) ([]string, bool) {
	if q == "" || name != "" || ExplicitAddress(q) {
		return nil, false
	}
	var names []string
	for _, h := range hosts {
		if h.Name == q {
			return nil, false
		}
		if strings.Contains(strings.ToLower(h.Name), strings.ToLower(q)) {
			names = append(names, h.Name)
		}
	}
	return names, true
}

// SavePreset updates tenant defaults (empty name) or a named preset.
// A nil preset removes an unused named preset.
func SavePreset(t, name string, p *config.Preset) error {
	return editHosts(t, func(f *config.HostsFile) error {
		switch {
		case p == nil:
			for _, h := range f.Hosts {
				if h.Preset == name {
					return fmt.Errorf("preset %s is used by %s", name, h.Name)
				}
			}
			delete(f.Presets, name)
		case name == "":
			f.Defaults = *p
		default:
			if f.Presets == nil {
				f.Presets = make(map[string]config.Preset)
			}
			f.Presets[name] = *p
		}
		return nil
	})
}
