package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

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
		if err := checkPolicyValue(k, val); err != nil {
			return err
		}
	}
	err := n.Decode(v)
	if e, ok := err.(*yaml.TypeError); ok && len(e.Errors) > 0 {
		return errors.New(e.Errors[0])
	}
	return err
}

func checkPolicyValue(k, val *yaml.Node) error {
	if val.ShortTag() == "!!null" || val.Kind == yaml.ScalarNode && val.Value == "" {
		return fmt.Errorf("line %d: policy key %q has no value", k.Line, k.Value)
	}
	switch k.Value {
	case "groups", "hosts":
		return checkNamedRules(k.Value, val)
	case "allow", "deny", "cp_paths":
		return checkPolicyList(k, val)
	case "max_hosts":
		var hosts int
		if val.ShortTag() != "!!int" || val.Decode(&hosts) != nil || hosts < 1 {
			return fmt.Errorf("line %d: max_hosts needs a number from 1", k.Line)
		}
	}
	return nil
}

func checkPolicyList(k, val *yaml.Node) error {
	if val.Kind != yaml.SequenceNode || val.ShortTag() != "!!seq" || len(val.Content) == 0 {
		return fmt.Errorf("line %d: %s needs a non-empty list", k.Line, k.Value)
	}
	for _, item := range val.Content {
		s := policyValue(item)
		if s.Kind != yaml.ScalarNode || s.ShortTag() != "!!str" || strings.TrimSpace(s.Value) == "" {
			return fmt.Errorf("line %d: %s needs non-empty strings", item.Line, k.Value)
		}
	}
	return nil
}
