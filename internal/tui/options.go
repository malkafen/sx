package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// textinput displays every tab as a space. A changed value containing
// spaces no longer tells us which of those spaces represent stored tabs.
func tabbedField(name, original, edited string) (string, error) {
	if !strings.Contains(original, "\t") {
		return edited, nil
	}
	if strings.ReplaceAll(original, "\t", " ") == edited {
		return original, nil
	}
	if strings.Contains(edited, " ") {
		return "", fmt.Errorf("%s contains tabs, edit hosts.yaml", name)
	}
	return edited, nil
}

func (f *hostForm) readNoteAndOptions(h *config.Host) (int, error) {
	note, err := tabbedField("note", f.orig.Note, f.in[fNote].Value())
	if err != nil {
		return fNote, err
	}
	h.Note = note
	if note != f.orig.Note && !strings.Contains(note, "\t") {
		h.Note = strings.TrimSpace(note)
	}

	opts, err := parseOptions(strings.TrimSpace(f.in[fOptions].Value()))
	if err != nil {
		return fOptions, err
	}
	for _, k := range slices.Sorted(maps.Keys(opts)) {
		opts[k], err = tabbedField(k, f.orig.Options[k], opts[k])
		if err != nil {
			return fOptions, err
		}
	}
	h.Options = opts
	return -1, nil
}
