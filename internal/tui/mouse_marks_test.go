package tui

import (
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestMouseAndEnterWithHiddenMarks(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"web1", "web2", "web3"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		marks []string
		want  string
	}{
		{"none", nil, "web1"},
		{"one", []string{"web2"}, "web1"},
		{"two", []string{"web2", "web3"}, "web1"},
		{"enter", []string{"web2", "web3"}, "web2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyMsg{Type: tea.KeyDown})
			for range tc.marks {
				m.Update(tea.KeyMsg{Type: tea.KeySpace})
			}
			m.Update(digitKey("/web1"))
			if len(m.shown) != 1 || m.shown[0].Name != "web1" || !slices.Equal(m.marked, tc.marks) {
				t.Fatal("expected web1 alone with marks hidden")
			}
			if tc.name == "enter" {
				m.Update(tea.KeyMsg{Type: tea.KeyEnter})
				if m.conn != nil {
					t.Fatal("first Enter should leave search")
				}
				m.Update(tea.KeyMsg{Type: tea.KeyEnter})
				if m.batch == nil || len(m.batch.reqs) != 1 || m.batch.reqs[0].Target != "web3" || len(m.marked) != 0 {
					t.Fatal("second Enter should open both marks")
				}
			} else {
				for range 2 {
					m.Update(tea.MouseMsg{X: 7, Y: 4, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
					m.Update(tea.MouseMsg{X: 7, Y: 4, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
				}
				if m.batch == nil || m.batch.n != 1 || !slices.Equal(m.marked, tc.marks) {
					t.Errorf("double click used marks: %v", m.marked)
				}
			}
			if m.conn == nil || m.conn.s == nil || m.conn.s.Host != tc.want {
				t.Fatalf("expected only %s to start", tc.want)
			}
		})
	}
}
