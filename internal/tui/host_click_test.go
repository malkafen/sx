package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestDoubleClickAfterHostListChange(t *testing.T) {
	setup(t, "lab", "ops")
	for _, name := range []string{"db1", "web1"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.AddHost("ops", config.Host{Name: "db1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	press := tea.MouseClickMsg{X: 5, Y: 4, Button: tea.MouseLeft}
	release := tea.MouseReleaseMsg(press)
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	for _, tc := range []struct {
		name, tenant, want string
		change             tea.KeyPressMsg
		held               bool
	}{
		{"filter", "lab", "web1", digitKey("/web1"), false},
		{"tenant", "ops", "db1", tab, false},
		{"held across filter", "lab", "web1", digitKey("/web1"), true},
		{"held across tenant", "ops", "db1", tab, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			click := func() { m.Update(press); m.Update(release) }
			if tc.held {
				m.Update(press)
				m.Update(tc.change)
				m.Update(release)
			} else {
				click()
				m.Update(tc.change)
			}
			if !m.clickAt.IsZero() {
				t.Fatal("list change carried a click to the new row")
			}
			click()
			if h := m.selected(); m.conn != nil || m.tenant != tc.tenant || h == nil || h.Name != tc.want {
				t.Fatalf("one click started a connection or missed %s.%s", tc.tenant, tc.want)
			}
			click()
			if m.conn == nil || m.conn.s.Retry().Target != tc.want {
				t.Fatalf("double click did not connect to %s", tc.want)
			}
		})
	}
}
