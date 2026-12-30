package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
)

// Request is what the user asked to connect to.
type Request struct {
	Preset    string
	Tenant    string
	Target    string   // saved host name or [user@]host[:port]
	SavedOnly bool     // reject an unknown name instead of treating it as an address
	Args      []string // ssh options, then the remote command (optionally after --)
	Name      string   // name for a new address (default: the address)
	// Groups go to the new host, or are added to the saved one, after a
	// successful login.
	Groups []string
	// Local runs a shell on this machine ($SHELL, else /bin/sh) in place of
	// ssh; Target and the rest are ignored.
	Local    bool
	selected *config.HostsFile
	checked  []*config.Host
}

// LocalLabel names a local shell session.
const LocalLabel = "local"

// LineParts holds the optional host name, groups and remaining SSH arguments.
type LineParts struct {
	Name   string
	Groups []string
	Rest   []string
}

// SplitLine sets the requested @preset and separates -n and +groups from
// the SSH arguments without changing the remote command. On error it returns
// zero LineParts and keeps any preset already set on r.
func (r *Request) SplitLine(args []string) (LineParts, error) {
	var parts LineParts
	i := 0
	for i < len(args) {
		a := args[i]
		if v, ok := strings.CutPrefix(a, "@"); ok {
			if err := r.setPreset(v); err != nil {
				return LineParts{}, err
			}
			i++
			continue
		}
		if v, ok := strings.CutPrefix(a, "-n"); ok {
			var err error
			parts.Name, i, err = parseName(v, args, i)
			if err != nil {
				return LineParts{}, err
			}
			continue
		}
		if len(a) > 1 && a[0] == '+' {
			gs, err := config.ParseGroups(a[1:])
			if err != nil {
				return LineParts{}, err
			}
			parts.Groups, _ = addGroups(parts.Groups, gs)
			i++
			continue
		}
		n := sshOptionLen(args[i:])
		if n == 0 {
			break
		}
		parts.Rest = append(parts.Rest, args[i:i+n]...)
		i += n
	}
	parts.Rest = append(parts.Rest, args[i:]...)
	return parts, nil
}

func (r *Request) setPreset(v string) error {
	if v == "" || r.Preset != "" {
		return fmt.Errorf("use one @preset")
	}
	r.Preset = v
	return nil
}

func parseName(v string, args []string, i int) (string, int, error) {
	if v == "" {
		if i++; i == len(args) {
			return "", i, fmt.Errorf("-n needs a name")
		}
		v = args[i]
	}
	h := config.Host{Name: v, Host: "x"}
	return v, i + 1, h.Validate()
}

func sshOptionLen(args []string) int {
	a := args[0]
	if a == "--" || len(a) < 2 || a[0] != '-' {
		return 0
	}
	if runner.TakesArg(a) && len(args) > 1 {
		return 2
	}
	return 1
}

// addGroups appends the groups of add missing in have; added lists them.
func addGroups(have, add []string) (out, added []string) {
	for _, g := range add {
		if !slices.Contains(have, g) {
			have = append(have, g)
			added = append(added, g)
		}
	}
	return have, added
}

func localRequest(tenant string) Request {
	return Request{Tenant: tenant, Target: LocalLabel, Local: true}
}

// DraftHost parses a new address and its search-line arguments for editing
// without connecting. Only a saved host can be used as a jump in the form.
func DraftHost(tenant, target string, args []string) (config.Host, error) {
	var r Request
	parts, err := r.SplitLine(args)
	if err != nil {
		return config.Host{}, err
	}
	f, err := config.LoadHosts(tenant)
	if err != nil {
		return config.Host{}, err
	}
	opts, _ := runner.SplitSSHArgs(parts.Rest)
	if err := validateFormOptions(opts); err != nil {
		return config.Host{}, err
	}
	a, _, err := parseAdhoc(f, tenant, target, opts)
	if err != nil {
		return config.Host{}, err
	}
	if a.foreignJmp != "" {
		return config.Host{}, fmt.Errorf("save the jump host first")
	}
	h := a.rawHost()
	if err := config.ValidateStoredIdentity(h.Identity); err != nil {
		return config.Host{}, err
	}
	h.Name, h.Groups, h.Preset = parts.Name, parts.Groups, r.Preset
	return h, nil
}

func validateFormOptions(opts []string) error {
	// SSH can take extra options and multiple keys. The form has one field per option.
	seen := make(map[string]bool)
	for i := 0; i < len(opts); i++ {
		flag := opts[i][:2]
		if !strings.ContainsAny(flag[1:], "lpiJ") {
			return fmt.Errorf("the form accepts only SSH options -l, -p, -i and -J")
		}
		if seen[flag] {
			return fmt.Errorf("use %s once in the form", flag)
		}
		seen[flag] = true
		if runner.TakesArg(opts[i]) {
			i++
		}
	}
	return nil
}
