package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestSavedHostFromAppliedFilter(t *testing.T) {
	for _, key := range []rune{'a', 'y'} {
		t.Run(string(key), func(t *testing.T) {
			setup(t, "lab")
			if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			defer m.shutdown()
			m.Update(digitKey("/web1"))
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.typing || m.filter.Value() != "web1" {
				t.Fatal("expected an applied filter")
			}
			m.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl})
			f := m.ov.(*hostForm)
			f.in[fName].SetValue("api")
			f.in[fAddress].SetValue("192.0.2.2")
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if m.ov != nil || m.filter.Value() != "" || m.selected() == nil || m.selected().Name != "api" {
				t.Fatalf("new host hidden after save: %q, filter %q", m.status, m.filter.Value())
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.conn == nil || m.conn.s.Retry().Target != "api" {
				t.Fatal("Enter did not open the saved host")
			}
		})
	}
}

func TestPasteFromAppliedFilter(t *testing.T) {
	for _, tc := range []struct{ filter, want string }{
		{"beta", ""},
		{"alpha", "alpha"},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			setup(t, "lab")
			for _, h := range []config.Host{
				{Name: "alpha", Host: "192.0.2.1"},
				{Name: "beta", Host: "192.0.2.2"},
			} {
				if err := app.AddHost("lab", h); err != nil {
					t.Fatal(err)
				}
			}
			m := New(Options{Tenant: "lab"}).(*model)
			defer m.shutdown()
			enter := tea.KeyPressMsg{Code: tea.KeyEnter}
			m.Update(digitKey("yy"))
			m.Update(digitKey("/" + tc.filter))
			m.Update(enter)
			if m.typing || m.filter.Value() != tc.filter {
				t.Fatal("expected an applied filter")
			}
			m.Update(digitKey("p"))
			if h := m.selected(); h == nil || h.Name != "alpha-2" || m.filter.Value() != tc.want {
				t.Errorf("after paste: selected %v, filter %q", h, m.filter.Value())
			}
			m.Update(enter)
			if m.conn == nil || m.conn.s.Retry().Target != "alpha-2" {
				t.Fatal("Enter did not open the pasted host")
			}
		})
	}
}
