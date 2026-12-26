package config

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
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

func (p *Policy) UnmarshalYAML(n *yaml.Node) error {
	type plain Policy
	return decodePolicy(n, (*plain)(p), "tenant", "groups", "hosts")
}

func (r *Rule) UnmarshalYAML(n *yaml.Node) error {
	type plain Rule
	return decodePolicy(n, (*plain)(r), "mode", "allow", "deny", "cp", "cp_paths", "max_hosts")
}

func policyValue(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func checkNamedRules(key string, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode || n.ShortTag() != "!!map" {
		return fmt.Errorf("line %d: %s needs named rules", n.Line, key)
	}
	for i := 0; i < len(n.Content); i += 2 {
		name, rule := n.Content[i], n.Content[i+1]
		// Numeric and boolean names keep their spelling in a map with string keys.
		if name.Kind != yaml.ScalarNode || slices.Contains([]string{"!!merge", "!!null", "!!binary"}, name.ShortTag()) {
			return fmt.Errorf("line %d: invalid name in policy %s", name.Line, key)
		}
		if rule.ShortTag() == "!!null" {
			return fmt.Errorf("line %d: the rule is empty", rule.Line)
		}
	}
	return nil
}

// decodePolicy fails on what yaml.v3 would drop or coerce silently, since a
// misspelled rule would otherwise restrict nothing.
func decodePolicy(n *yaml.Node, v any, keys ...string) error {
	if n.Kind != yaml.MappingNode || n.ShortTag() != "!!map" {
		return fmt.Errorf("line %d: policy needs keys %s", n.Line, strings.Join(keys, ", "))
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, val := n.Content[i], policyValue(n.Content[i+1])
		if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" || !slices.Contains(keys, k.Value) {
			return fmt.Errorf("line %d: unsupported policy key %q", k.Line, k.Value)
		}
		if val.ShortTag() == "!!null" || val.Kind == yaml.ScalarNode && val.Value == "" {
			return fmt.Errorf("line %d: policy key %q has no value", k.Line, k.Value)
		}
		switch k.Value {
		case "groups", "hosts":
			if err := checkNamedRules(k.Value, val); err != nil {
				return err
			}
		case "allow", "deny", "cp_paths":
			if val.Kind != yaml.SequenceNode || val.ShortTag() != "!!seq" || len(val.Content) == 0 {
				return fmt.Errorf("line %d: %s needs a non-empty list", k.Line, k.Value)
			}
			for _, item := range val.Content {
				s := policyValue(item)
				if s.Kind != yaml.ScalarNode || s.ShortTag() != "!!str" || strings.TrimSpace(s.Value) == "" {
					return fmt.Errorf("line %d: %s needs non-empty strings", item.Line, k.Value)
				}
			}
		case "max_hosts":
			var hosts int
			if val.ShortTag() != "!!int" || val.Decode(&hosts) != nil || hosts < 1 {
				return fmt.Errorf("line %d: max_hosts needs a number from 1", k.Line)
			}
		}
	}
	err := n.Decode(v)
	if e, ok := err.(*yaml.TypeError); ok && len(e.Errors) > 0 {
		return errors.New(e.Errors[0])
	}
	return err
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
	switch eff.Mode {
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
	switch eff.CP {
	case CopyNone, CopyDownload, CopyUpload, CopyBoth:
	default:
		return fmt.Errorf("invalid cp %q: use none, download, upload or both", r.CP)
	}
	if len(r.CPPaths) > 0 && eff.CP == CopyNone {
		return errors.New("cp_paths needs cp download, upload or both")
	}
	for _, p := range r.CPPaths {
		if !path.IsAbs(p) || path.Clean(p) != p || unsafePath(p) {
			return fmt.Errorf("invalid cp_paths entry %q: use a clean absolute path", p)
		}
	}
	if r.MaxHosts < 0 {
		return errors.New("max_hosts needs a number from 1")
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
