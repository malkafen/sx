package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func openHostForPaste(t *testing.T, field int) *model {
	t.Helper()
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	f.in[fName].SetValue("fresh")
	f.in[fAddress].SetValue("new.example.com")
	f.setFocus(field)
	return m
}

func pasteFormText(m *model, text string) {
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.PasteMsg{Content: text})
	m.Update(tea.PasteEndMsg{})
}

func TestPasteLongGroups(t *testing.T) {
	var groups []string
	for i := range 60 {
		groups = append(groups, fmt.Sprintf("group%03d", i))
	}
	text := strings.Join(groups, ",")
	for name, chunks := range map[string][]string{
		"single": {text},
		"split":  {text[:510], text[510:]},
	} {
		t.Run(name, func(t *testing.T) {
			m := openHostForPaste(t, fGroups)
			for _, chunk := range chunks {
				pasteFormText(m, chunk)
			}
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			h := hostsOf(t, "lab").Find("fresh")
			if h == nil {
				t.Fatal("host not saved")
			}
			if !slices.Equal(h.Groups, groups) {
				t.Fatalf("saved %d groups, want %d: %v", len(h.Groups), len(groups), h.Groups)
			}
		})
	}
}

func TestPasteLongNote(t *testing.T) {
	for _, n := range []int{511, 512, 513} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			m := openHostForPaste(t, fNote)
			note := strings.Repeat("x", n)
			pasteFormText(m, note)
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			h := hostsOf(t, "lab").Find("fresh")
			if h == nil {
				t.Fatal("host not saved")
			}
			if h.Note != note {
				t.Errorf("new note length = %d, want %d", len(h.Note), n)
			}
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			m.ov.(*hostForm).setFocus(fNote)
			pasteFormText(m, "-tail")
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if got := hostsOf(t, "lab").Find("fresh").Note; got != note+"-tail" {
				t.Errorf("edited note length = %d, want %d", len(got), n+5)
			}
		})
	}
}
