package tui

import (
	"crypto/rand"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestPasswordOfferRoute(t *testing.T) {
	for _, stage := range []string{"offer", "confirm", "write", "unchanged"} {
		t.Run(stage, func(t *testing.T) {
			setup(t, "lab")
			if err := app.AddHost("lab", config.Host{Name: "gate", Host: "192.0.2.2"}); err != nil {
				t.Fatal(err)
			}
			s, err := app.Prepare(app.Request{Tenant: "lab", Target: "user@192.0.2.1"})
			if err != nil {
				t.Fatal(err)
			}
			name, err := s.SaveAddress()
			if err != nil || name == "" {
				t.Fatalf("save: %v", err)
			}
			s.Result = app.Result{Host: name, Authed: true, ManualPassword: true, Typed: rand.Text()}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.master = rand.Text()
			if err := app.CreateVault(m.master); err != nil {
				t.Fatal(err)
			}
			change := func() {
				t.Helper()
				if err := app.SavePreset("lab", "", &config.Preset{Jump: "gate"}); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "offer" {
				change()
			}
			m.offerPassword(s)
			if stage == "offer" {
				if len(m.offers) != 0 {
					t.Fatal("offered after gateway change")
				}
				return
			}
			if len(m.offers) != 1 {
				t.Fatal("missing offer")
			}
			if stage == "confirm" {
				change()
			}
			cmd := m.offers[0].yes(m)
			if stage == "confirm" {
				if cmd != nil || !m.isErr {
					t.Fatal("accepted stale confirmation")
				}
				return
			}
			if stage == "write" {
				change()
			}
			m.Update(cmd())
			has, err := app.HasPassword("lab", m.master, name)
			if err != nil || has != (stage == "unchanged") {
				t.Fatalf("stored = %t, error = %v", has, err)
			}
		})
	}
}

func TestPasswordOfferRouteOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, target, preset, jump string
		offer                      bool
	}{
		{"one-time", "web", "vpn", "", false},
		{"multiple", "user@192.0.2.1", "", "192.0.2.3,192.0.2.4", false},
		{"single", "user@192.0.2.1", "", "192.0.2.3", true},
		{"saved", "user@192.0.2.1", "", "gate", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.5"}, {Name: "gate", Host: "192.0.2.2"}}, Presets: map[string]config.Preset{"vpn": {Jump: "gate"}}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			req := app.Request{Tenant: "lab", Target: tc.target, Preset: tc.preset}
			if tc.jump != "" {
				req.Args = []string{"-J", tc.jump}
			}
			s, err := app.Prepare(req)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveAddress(); err != nil && !app.IsWarning(err) {
				t.Fatal(err)
			}
			if s.Host == "" {
				t.Fatal("missing host")
			}
			s.Result = app.Result{Host: s.Host, Authed: true, ManualPassword: true}
			m := &model{}
			m.offerPassword(s)
			if (len(m.offers) == 1) != tc.offer {
				t.Errorf("got %d offers", len(m.offers))
			}
		})
	}
}
