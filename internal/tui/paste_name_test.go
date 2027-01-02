package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestPasteAvailableName(t *testing.T) {
	long := strings.Repeat("a", 63)
	for _, tc := range []struct{ name, tenant string }{
		{"app-", "lab"}, {long, "lab"},
		{"app-", "other"}, {long, "other"},
	} {
		t.Run(tc.tenant+"/"+tc.name, func(t *testing.T) {
			setup(t, "lab", "other")
			if err := app.AddHost("lab", config.Host{Name: tc.name, Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			defer m.shutdown()
			if tc.tenant == "lab" {
				m.Update(digitKey("dd"))
				m.Update(digitKey("y"))
			} else {
				m.Update(digitKey("yy"))
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			}
			m.Update(digitKey("p"))
			saved := hostsOf(t, tc.tenant).Hosts
			if len(saved) != 1 || saved[0].Name != tc.name {
				t.Fatalf("paste %q: saved %v, status %q", tc.name, saved, m.status)
			}
			if h := m.selected(); h == nil || h.Name != tc.name {
				t.Fatalf("selected %v, want %q", h, tc.name)
			}
		})
	}
}

func TestPasteRepeatedName(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	m.Update(digitKey("yy"))
	for _, want := range []string{"web-2", "web-3"} {
		m.Update(digitKey("p"))
		if saved := hostsOf(t, "lab"); saved.Find(want) == nil || saved.Find("web") == nil {
			t.Fatalf("paste %q: saved %v", want, saved.Hosts)
		}
	}
}
