package config

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// Values of Rule.Mode.
const (
	ModeDeny     = "deny"
	ModeReadonly = "readonly"
	ModeAllow    = "allow"
)

// Values of Rule.CP.
const (
	CopyNone     = "none"
	CopyDownload = "download"
	CopyUpload   = "upload"
	CopyBoth     = "both"
)

// Policy limits what sx run, sx cp and sx target -- command do in a tenant.
// It guards against mistakes: the same OS user can edit it or call ssh.
type Policy struct {
	Tenant *Rule           `yaml:"tenant,omitempty"`
	Groups map[string]Rule `yaml:"groups,omitempty"`
	Hosts  map[string]Rule `yaml:"hosts,omitempty"`
}

// Rule restricts commands and copies. An empty Mode means ModeAllow; an empty
// CP means CopyBoth with ModeAllow, else CopyNone.
type Rule struct {
	Mode     string   `yaml:"mode,omitempty" json:"mode"`
	Allow    []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Deny     []string `yaml:"deny,omitempty" json:"deny,omitempty"`
	CP       string   `yaml:"cp,omitempty" json:"cp"`
	CPPaths  []string `yaml:"cp_paths,omitempty" json:"cp_paths,omitempty"`
	MaxHosts int      `yaml:"max_hosts,omitempty" json:"max_hosts,omitempty"`
}

// ScopedRule is a rule with its defaults filled in and the place it is set:
// Level is tenant, group or host, Name the group or host.
type ScopedRule struct {
	Level string `json:"level"`
	Name  string `json:"name,omitempty"`
	Rule
}

// Label names the rule in messages.
func (r ScopedRule) Label() string {
	if r.Name == "" {
		return r.Level
	}
	return r.Name
}

func (f *HostsFile) validatePolicy() error {
	p := f.Policy
	if p == nil {
		return nil
	}
	if p.Tenant != nil {
		if err := p.Tenant.validate(); err != nil {
			return fmt.Errorf("policy of the tenant: %w", err)
		}
	}
	for _, g := range slices.Sorted(maps.Keys(p.Groups)) {
		r := p.Groups[g]
		if !groupRe.MatchString(g) {
			return fmt.Errorf("policy: invalid group %q", g)
		}
		if err := r.validate(); err != nil {
			return fmt.Errorf("policy of group %s: %w", g, err)
		}
	}
	for _, h := range slices.Sorted(maps.Keys(p.Hosts)) {
		r := p.Hosts[h]
		if f.Find(h) == nil {
			return fmt.Errorf("policy: host %q not found in tenant", h)
		}
		if err := r.validate(); err != nil {
			return fmt.Errorf("policy of host %s: %w", h, err)
		}
	}
	return nil
}

func (r Rule) validate() error {
	if r.Mode == "" && r.CP == "" && r.MaxHosts == 0 && len(r.Allow)+len(r.Deny)+len(r.CPPaths) == 0 {
		return errors.New("the rule is empty")
	}
	eff := r.effective()
	if err := r.validateMode(eff.Mode); err != nil {
		return err
	}
	if err := r.validatePatterns(); err != nil {
		return err
	}
	if err := eff.validateCopy(); err != nil {
		return err
	}
	if r.MaxHosts < 0 {
		return errors.New("max_hosts needs a number from 1")
	}
	return nil
}

func (r Rule) validateMode(mode string) error {
	switch mode {
	case ModeDeny:
		if r.CP != "" || r.MaxHosts != 0 || len(r.Allow)+len(r.Deny)+len(r.CPPaths) > 0 {
			return errors.New("mode deny goes without other keys")
		}
	case ModeReadonly:
		if len(r.Deny) > 0 {
			return errors.New("deny patterns need mode allow")
		}
	case ModeAllow:
		if len(r.Allow) > 0 {
			return errors.New("allow patterns need mode readonly")
		}
	default:
		return fmt.Errorf("invalid mode %q: use deny, readonly or allow", r.Mode)
	}
	return nil
}

func (r Rule) validatePatterns() error {
	for _, p := range slices.Concat(r.Allow, r.Deny) {
		words := splitWords(p)
		if len(words) == 0 {
			return errors.New("empty command pattern")
		}
		for _, w := range words {
			if w != "*" && shellSyntax(w) {
				return fmt.Errorf("invalid pattern %q: use plain words and * as a whole word", p)
			}
		}
	}
	return nil
}

func (r Rule) validateCopy() error {
	switch r.CP {
	case CopyNone, CopyDownload, CopyUpload, CopyBoth:
	default:
		return fmt.Errorf("invalid cp %q: use none, download, upload or both", r.CP)
	}
	if len(r.CPPaths) > 0 && r.CP == CopyNone {
		return errors.New("cp_paths needs cp download, upload or both")
	}
	for _, p := range r.CPPaths {
		if !path.IsAbs(p) || path.Clean(p) != p || unsafePath(p) {
			return fmt.Errorf("invalid cp_paths entry %q: use a clean absolute path", p)
		}
	}
	return nil
}

func (r Rule) effective() Rule {
	if r.Mode == "" {
		r.Mode = ModeAllow
	}
	if r.CP == "" {
		r.CP = CopyNone
		if r.Mode == ModeAllow {
			r.CP = CopyBoth
		}
	}
	return r
}

// RulesFor returns the rules for h from the tenant, its groups and the host
// itself. Each of them must permit an action, so the strictest one wins.
func (f *HostsFile) RulesFor(h Host) []ScopedRule {
	p := f.Policy
	if p == nil {
		return nil
	}
	var out []ScopedRule
	if p.Tenant != nil {
		out = append(out, ScopedRule{Level: "tenant", Rule: p.Tenant.effective()})
	}
	for _, g := range h.Groups {
		if r, ok := p.Groups[g]; ok {
			out = append(out, ScopedRule{Level: "group", Name: g, Rule: r.effective()})
		}
	}
	if r, ok := p.Hosts[h.Name]; ok {
		out = append(out, ScopedRule{Level: "host", Name: h.Name, Rule: r.effective()})
	}
	return out
}

func (r ScopedRule) limitsCommands() bool { return r.Mode != ModeAllow || len(r.Deny) > 0 }

// DenyRun returns why the rule forbids command in a run on hosts hosts, ""
// if it does not. script tells that the command reads a script from stdin.
func (r ScopedRule) DenyRun(command []string, script bool, hosts int) string {
	if r.Mode == ModeDeny {
		return ModeDeny
	}
	if r.MaxHosts > 0 && hosts > r.MaxHosts {
		return fmt.Sprintf("max_hosts %d", r.MaxHosts)
	}
	if !r.limitsCommands() {
		return ""
	}
	if script {
		return r.Mode + ", no scripts"
	}
	return r.denyCommand(command)
}

func (r ScopedRule) denyCommand(command []string) string {
	// ssh joins the arguments with spaces and the remote shell splits them
	// again, so the words to match are not those of argv.
	line := strings.Join(command, " ")
	if shellSyntax(line) {
		return r.Mode + ", no shell syntax"
	}
	words := splitWords(line)
	if r.Mode == ModeReadonly {
		if slices.ContainsFunc(r.Allow, func(p string) bool { return matchWords(p, words) }) {
			return ""
		}
		return ModeReadonly
	}
	for len(words) > 0 && strings.Contains(words[0], "=") { // NAME=value before the command
		words = words[1:]
	}
	for _, p := range r.Deny {
		if matchWords(p, words) {
			return fmt.Sprintf("deny %q", p)
		}
	}
	return ""
}

// DenyCopy returns why the rule forbids a copy to (upload) or from the remote
// path p, "" if it does not.
func (r ScopedRule) DenyCopy(upload bool, p string) string {
	if r.Mode == ModeDeny {
		return ModeDeny
	}
	want := CopyDownload
	if upload {
		want = CopyUpload
	}
	if r.CP != CopyBoth && r.CP != want {
		return "cp " + r.CP
	}
	return r.denyCopyPath(p)
}

func (r ScopedRule) denyCopyPath(p string) string {
	if r.CP == CopyBoth && len(r.CPPaths) == 0 && !r.limitsCommands() {
		return ""
	}
	// The legacy scp protocol hands the path to the remote shell.
	if unsafePath(p) {
		return "cp, no spaces or shell syntax in the path"
	}
	if len(r.CPPaths) > 0 && !underPaths(r.CPPaths, p) {
		return "cp_paths"
	}
	return ""
}

func underPaths(prefixes []string, p string) bool {
	// Not cleaned away: through a symlink a/.. is not the parent of a.
	if !path.IsAbs(p) || slices.Contains(strings.Split(p, "/"), "..") {
		return false
	}
	p = path.Clean(p)
	return slices.ContainsFunc(prefixes, func(pfx string) bool {
		return p == pfx || strings.HasPrefix(p, strings.TrimSuffix(pfx, "/")+"/")
	})
}

// shellSyntax reports characters that let a shell run something else than the
// plain words of s.
func shellSyntax(s string) bool {
	return strings.ContainsFunc(s, func(c rune) bool {
		return c < ' ' || c == 0x7f || strings.ContainsRune(";|&$`()<>{}[]*?!#'\"\\", c)
	})
}

func unsafePath(p string) bool { return shellSyntax(p) || strings.Contains(p, " ") }

// splitWords splits at ASCII spaces only: a shell keeps other Unicode spaces
// inside a word.
func splitWords(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return c == ' ' })
}

// matchWords compares word by word; * is any one word, at the end any number
// of words.
func matchWords(pattern string, words []string) bool {
	p := splitWords(pattern)
	for i, w := range p {
		if w == "*" && i == len(p)-1 {
			return true
		}
		if i >= len(words) || w != "*" && w != words[i] {
			return false
		}
	}
	return len(p) == len(words)
}
