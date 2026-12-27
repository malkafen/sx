package tui

import (
	"slices"
	"strings"
)

func (m *model) emptyListHint() string {
	const hint = "  no hosts yet: press /, type user@host and enter"
	if m.prefixKey().Key == "ctrl+a" {
		return hint
	}
	return hint + ", or ctrl+a"
}

func (m *model) availableListHints(hints string) string {
	if m.prefixKey() == defaultPrefix {
		return hints
	}
	if m.prefixKey().Key == "ctrl+q" {
		return strings.Replace(hints, "^q quit", "^c quit", 1)
	}
	shortcut := strings.ToLower(m.prefixKey().Label()) + " "
	parts := strings.Split(hints, " · ")
	parts = slices.DeleteFunc(parts, func(part string) bool {
		return strings.HasPrefix(part, shortcut)
	})
	return strings.Join(parts, " · ")
}
