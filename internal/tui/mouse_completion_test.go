package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/config"
)

func TestMouseOnCompletion(t *testing.T) {
	setup(t, "lab")
	f := &config.HostsFile{
		Presets: map[string]config.Preset{"vpn": {Port: 2222}},
		Hosts: []config.Host{
			{Name: "web1", Host: "192.0.2.1", User: "user", Groups: []string{"vpn"}, Note: "+vpn"},
			{Name: "web2", Host: "192.0.2.2", User: "user"},
		},
	}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, line string
		marked     bool
	}{
		{"preset", "web1 @vpn", false},
		{"hidden mark", "web1 @vpn", true},
		{"group", "web1 +vpn", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			sized(m, 100, 24)
			if tc.marked {
				m.Update(digitKey("j "))
			}
			m.Update(digitKey("/" + tc.line))
			row := strings.Split(ansi.Strip(m.View()), "\n")[4]
			if !m.typing || len(m.shown) != 1 || m.shown[0].Name != "web1" || !strings.Contains(row, "tab complete") || strings.Contains(row, "web1") || m.isMarked("web2") != tc.marked {
				t.Fatalf("expected a completion over web1, row %q, %d matches, marks %v", row, len(m.shown), m.marked)
			}
			for range 2 {
				m.Update(tea.MouseMsg{X: 7, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
				m.Update(tea.MouseMsg{X: 7, Y: 4, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
			}
			if m.conn != nil && m.conn.s != nil {
				t.Fatalf("double click on %q opened %s (%s) with preset %q", row, m.conn.s.Host, m.conn.s.PreparedAddress(), m.conn.s.Retry().Preset)
			}
			if m.conn != nil || m.batch != nil || !m.typing || m.filter.Value() != tc.line || m.isMarked("web2") != tc.marked {
				t.Fatal("completion click affected the search or selection")
			}
			if tc.name == "preset" {
				m.Update(tea.KeyMsg{Type: tea.KeyEnter})
				if m.conn == nil || m.conn.s == nil || m.conn.s.Retry().Preset != "vpn" || !strings.HasSuffix(m.conn.s.PreparedAddress(), ":2222") {
					t.Fatalf("Enter did not apply the preset: %s", m.status)
				}
			}
		})
	}
}

func TestMouseBelowCompletion(t *testing.T) {
	setup(t, "lab")
	f := &config.HostsFile{
		Presets: map[string]config.Preset{"vpn": {Port: 2222}},
		Hosts: []config.Host{
			{Name: "web1", Host: "192.0.2.1", User: "user", Groups: []string{"vpn"}},
			{Name: "web2", Host: "192.0.2.2", User: "user", Groups: []string{"vpn"}},
		},
	}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(digitKey("/web @vpn"))
	rows := strings.Split(ansi.Strip(m.View()), "\n")
	if !strings.Contains(rows[4], "tab complete") || !strings.Contains(rows[5], "web2") {
		t.Fatalf("expected web2 below completion: %q", rows[4:6])
	}
	click := func(y int) {
		m.Update(tea.MouseMsg{X: 7, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		m.Update(tea.MouseMsg{X: 7, Y: y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	}
	click(5)
	click(4)
	if m.cur != 1 || !m.clickAt.IsZero() || !m.typing {
		t.Fatal("completion click must preserve the cursor and interrupt a double-click")
	}
	click(5)
	if m.conn != nil || !m.typing {
		t.Fatal("two clicks separated by a hint click opened a host")
	}
	click(5)
	if m.conn == nil || m.conn.s == nil || m.conn.s.Host != "web2" {
		t.Fatalf("visible row did not open web2: %s", m.status)
	}
}
