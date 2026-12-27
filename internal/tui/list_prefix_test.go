package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestHostPrefixHints(t *testing.T) {
	profile := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	lipgloss.SetColorProfile(termenv.ANSI256)
	setup(t, "lab")
	for _, key := range []string{"ctrl+a", "ctrl+e", "ctrl+y", "ctrl+d", "ctrl+p", "ctrl+t", "ctrl+x", "ctrl+q", "ctrl+b"} {
		t.Run(key, func(t *testing.T) {
			pfx, err := config.ParsePrefix(key)
			if err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab", Prefix: key}).(*model)
			t.Cleanup(m.shutdown)
			sized(m, 140, 32)
			if key == "ctrl+a" && strings.Contains(ansi.Strip(m.View()), "or ctrl+a") {
				t.Error("empty list advertises conflicting shortcut")
			}
			if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := app.RemoveHost("lab", "web"); err != nil {
					t.Error(err)
				}
			})
			m.reload("web")
			if key != "ctrl+b" && strings.Contains(ansi.Strip(m.View()), strings.ToLower(pfx.Label())+" ") {
				t.Error("footer advertises the prefix as a list command")
			}
			m.Update(tea.KeyMsg{Type: tea.KeyF1})
			help := strings.Join(m.ov.(*text).lines, "\n")
			if key != "ctrl+b" && !strings.Contains(help, "\n"+key+"        prefix") {
				t.Errorf("missing prefix conflict in help for %s", key)
			}
			if key == "ctrl+t" && strings.Contains(help, "(ctrl+t: lock vault)") {
				t.Error("vault help advertises a shortcut taken by the prefix")
			}
			m.Update(digitKey("q"))
			m.Update(tea.KeyMsg{Type: tea.KeyType(pfx.Byte)})
			if !m.prefix || m.ov != nil {
				t.Fatal("prefix did not take priority")
			}
			if key == "ctrl+t" {
				m.Update(digitKey("t"))
				if _, ok := m.ov.(*menu); !ok || !strings.Contains(help, "ctrl+t t: lock vault") {
					t.Error("missing tenant menu shortcut")
				}
			}
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			for _, action := range []struct {
				key  tea.KeyType
				hint string
			}{
				{tea.KeyCtrlA, "^a add"}, {tea.KeyCtrlE, "^e edit"},
			} {
				shortcut := tea.KeyMsg{Type: action.key}
				if shortcut.String() == key {
					continue
				}
				if !strings.Contains(ansi.Strip(m.View()), action.hint) || !strings.Contains(help, shortcut.String()+"        "+action.hint[3:]) {
					t.Errorf("missing available %s shortcut", shortcut)
				}
				m.Update(shortcut)
				if _, ok := m.ov.(*hostForm); !ok {
					t.Fatalf("%s did not open form", shortcut)
				}
				m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			}
		})
	}
}

func TestQuitHintWithCtrlQPrefix(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []string{"", "missing"} {
		t.Run(filter, func(t *testing.T) {
			m := New(Options{Tenant: "lab", Prefix: "ctrl+q", Filter: filter}).(*model)
			t.Cleanup(m.shutdown)
			sized(m, 80, 24)
			if v := ansi.Strip(m.View()); !strings.Contains(v, "^c quit") || strings.Contains(v, "^q quit") {
				t.Error("missing Ctrl+C exit hint")
			}
			m.Update(tea.KeyMsg{Type: tea.KeyF1})
			help := strings.Join(m.ov.(*text).lines, "\n")
			if !strings.Contains(help, "ctrl+c        quit") || strings.Contains(help, "ctrl+q        quit") {
				t.Error("missing Ctrl+C in help")
			}
			m.Update(digitKey("q"))
			checkQuit(t, m.key(tea.KeyMsg{Type: tea.KeyCtrlC}))
		})
	}
}
