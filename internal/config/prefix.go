package config

import (
	"fmt"
	"strings"
)

// DefaultPrefix is the session prefix key when config.yaml sets none, as in tmux.
const DefaultPrefix = "ctrl+b"

// Prefix is the key that starts a tab command in a session.
type Prefix struct {
	Key  string // as bubbletea names it, e.g. "ctrl+b"
	Byte byte   // what the key sends to a terminal
}

// Label is the short form shown on screen, e.g. ^B.
func (p Prefix) Label() string {
	return "^" + strings.ToUpper(strings.TrimPrefix(p.Key, "ctrl+"))
}

// ParsePrefix reads a control key: ctrl+b, C-b or ^b; letters except h, i and
// m (backspace, tab and enter on most terminals), \ ] ^ _ @ and space.
func ParsePrefix(s string) (Prefix, error) {
	k := controlKeyName(s)
	if k == "" {
		return Prefix{}, fmt.Errorf("invalid prefix %q: use a control key like ctrl+b", s)
	}
	if len(k) != 1 || !(k[0] >= 'a' && k[0] <= 'z' || strings.Contains(`\]^_@`, k)) || strings.Contains("him", k) {
		return Prefix{}, fmt.Errorf("invalid prefix %q: use ctrl+ with a letter (not h, i, m) or one of \\ ] ^ _ @ space", s)
	}
	c := k[0]
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	return Prefix{Key: "ctrl+" + k, Byte: c & 0x1f}, nil
}

func controlKeyName(s string) string {
	low := strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"ctrl+", "ctrl-", "c-", "^"} {
		rest, found := strings.CutPrefix(low, p)
		if !found {
			continue
		}
		if rest == "space" {
			return "@"
		}
		return rest
	}
	return ""
}

// LoadPrefix returns the prefix of config.yaml (key prefix), DefaultPrefix
// when unset; an invalid value gives the default and the error.
func LoadPrefix() (Prefix, error) {
	def, _ := ParsePrefix(DefaultPrefix)
	g, err := readGlobal()
	if err != nil {
		return def, err
	}
	if g.Prefix == "" {
		return def, nil
	}
	p, err := ParsePrefix(g.Prefix)
	if err != nil {
		return def, fmt.Errorf("%s: %w", "config.yaml", err)
	}
	return p, nil
}
