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

func TestMarkedFilterEscapeHints(t *testing.T) {
	profile := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	lipgloss.SetColorProfile(termenv.ANSI256)
	setup(t, "lab")
	for _, name := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	sized(m, 80, 24)
	m.Update(digitKey("j /web1"))
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.typing || len(m.shown) != 1 || !m.isMarked("web2") {
		t.Fatal("expected one hidden mark")
	}
	if v := filterFooter(m); !strings.Contains(v, "esc clear filter") || strings.Contains(v, "esc unmark") {
		t.Errorf("wrong filtered hint:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.filter.Value() != "" || !m.isMarked("web2") || !strings.Contains(filterFooter(m), "esc unmark") {
		t.Fatal("after clearing the filter Esc should unmark")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.marked) != 0 || strings.Contains(filterFooter(m), "esc unmark") {
		t.Fatal("second Esc did not clear marks")
	}
}

func TestFilteredPickerEscapeHint(t *testing.T) {
	m, mk := guestModel(t)
	tab := mk("web", m.tenant)
	m.switchTab(m.tabIndex(tab))
	m.pick(tab, true)
	sized(m, 80, 24)
	m.Update(digitKey("/'no-match"))
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if v := filterFooter(m); m.typing || !strings.Contains(v, "esc clear filter") || strings.Contains(v, "esc back") || strings.Contains(v, "…") {
		t.Errorf("incomplete picker hint: %q", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.picking == nil || !strings.Contains(filterFooter(m), "esc back") {
		t.Fatal("clearing filter left the picker")
	}
}

func filterFooter(m *model) string {
	v := strings.TrimRight(ansi.Strip(m.View()), "\r\n")
	return v[strings.LastIndexByte(v, '\n')+1:]
}
