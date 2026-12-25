package app

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// MissingHostError identifies an exact name absent from a tenant.
type MissingHostError struct {
	Name, Tenant string
}

func (e *MissingHostError) Error() string {
	return fmt.Sprintf("%q is not a saved host of tenant %s", e.Name, e.Tenant)
}

// Selection chooses saved hosts by name, group or regexp, then filters by group membership.
type Selection struct {
	Groups, Hosts, Require, Exclude []string
	Pattern                         *regexp.Regexp
}

// Active reports whether the request uses a selection instead of a single target.
func (sel Selection) Active() bool {
	return len(sel.Hosts) > 0 || len(sel.Groups) > 0 || sel.Pattern != nil
}

func (sel Selection) names(f *config.HostsFile, t string) ([]string, error) {
	if !sel.Active() {
		return nil, fmt.Errorf("no hosts selected")
	}
	wanted := make(map[string]bool, len(sel.Hosts))
	for _, name := range sel.Hosts {
		if f.Find(name) == nil {
			return nil, &MissingHostError{name, t}
		}
		wanted[name] = true
	}
	if err := sel.validateGroups(f, t); err != nil {
		return nil, err
	}
	var names []string
	for i := range f.Hosts {
		h := &f.Hosts[i]
		if sel.matches(h, wanted) {
			names = append(names, h.Name)
		}
	}
	if len(names) == 0 {
		if len(sel.Require)+len(sel.Exclude) > 0 {
			return nil, fmt.Errorf("no hosts match the filters in tenant %s", t)
		}
		if sel.Pattern != nil {
			return nil, fmt.Errorf("no hosts match --regex in tenant %s", t)
		}
		return nil, fmt.Errorf("no hosts in the groups %s of tenant %s", strings.Join(sel.Groups, ", "), t)
	}
	slices.Sort(names)
	return names, nil
}

func (sel Selection) validateGroups(f *config.HostsFile, t string) error {
	known := func(g string) bool {
		return slices.ContainsFunc(f.Hosts, func(h config.Host) bool { return h.InGroup(g) })
	}
	var unknown []string
	for _, g := range sel.Groups {
		if !known(g) {
			unknown = append(unknown, g)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("no hosts in the groups %s of tenant %s", strings.Join(unknown, ", "), t)
	}
	for _, g := range sel.Require {
		if !known(g) {
			return fmt.Errorf("unknown required group %q in tenant %s", g, t)
		}
	}
	for _, g := range sel.Exclude {
		if !known(g) {
			return fmt.Errorf("unknown excluded group %q in tenant %s", g, t)
		}
	}
	return nil
}

func (sel Selection) matches(h *config.Host, wanted map[string]bool) bool {
	if len(wanted) > 0 && !wanted[h.Name] {
		return false
	}
	if len(sel.Groups) > 0 && !slices.ContainsFunc(sel.Groups, h.InGroup) {
		return false
	}
	if sel.Pattern != nil {
		match := sel.Pattern.FindStringIndex(h.Name)
		if match == nil || match[0] != 0 || match[1] != len(h.Name) {
			return false
		}
	}
	return !slices.ContainsFunc(sel.Exclude, h.InGroup) &&
		!slices.ContainsFunc(sel.Require, func(g string) bool { return !h.InGroup(g) })
}
