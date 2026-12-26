package tui

import (
	"testing"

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
	for _, tc := range []struct {
		name, want string
		change     func(*model)
	}{
		{"filter", "web1", func(m *model) { m.Update(digitKey("/web1")) }},
		{"tenant", "db1", func(m *model) { m.enterTenant("ops") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			click := func() { m.press(5, 4); m.release(5, 4) }
			click()
			tc.change(m)
			click()
			if m.conn != nil || m.selected().Name != tc.want {
				t.Fatalf("one click started a connection or missed %s", tc.want)
			}
			click()
			if m.conn == nil || m.conn.s.Retry().Target != tc.want {
				t.Fatalf("double click did not connect to %s", tc.want)
			}
		})
	}
}
