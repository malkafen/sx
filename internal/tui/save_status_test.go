package tui

import (
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestSaveAtLoginReusedAddress(t *testing.T) {
	for _, tc := range []struct {
		name, requested string
		groups          []string
		want            loginStatus
	}{
		{name: "no status change", want: loginStatus{"prior", 1, true, true}},
		{name: "different name", requested: "new", want: loginStatus{"already saved as web", 2, false, false}},
		{name: "groups first", requested: "new", groups: []string{"ssh", "ops"}, want: loginStatus{"added web to groups ssh, ops", 2, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab")
			r := app.Request{Tenant: "lab", Target: "192.0.2.3", Name: tc.requested, Groups: tc.groups}
			s, err := app.Prepare(r)
			if err != nil {
				t.Fatal(err)
			}
			if err := app.AddHost("lab", config.Host{Name: "other", Host: "192.0.2.5"}); err != nil {
				t.Fatal(err)
			}
			if err := app.AddHost("lab", config.Host{Name: "web", Host: r.Target}); err != nil {
				t.Fatal(err)
			}
			m := &model{tenant: "lab"}
			m.setSlip("prior")
			m.saveAtLogin(s)
			if h := m.selected(); h == nil || h.Name != "web" || s.Host != "web" {
				t.Fatalf("reused host %q, selected %+v", s.Host, h)
			}
			checkLoginStatus(t, m, tc.want)
		})
	}
}

type loginStatus struct {
	text         string
	gen          int
	isErr, brief bool
}

func checkLoginStatus(t *testing.T, m *model, want loginStatus) {
	t.Helper()
	got := loginStatus{m.status, m.statusGen, m.isErr, m.brief}
	if got != want {
		t.Fatalf("login status %+v, want %+v", got, want)
	}
}

func TestSaveAtLoginJump(t *testing.T) {
	for _, tc := range []struct {
		jump, want string
		warning    bool
		gen        int
	}{
		{"192.0.2.2", "saved as new, jump as 192.0.2.2", false, 2},
		{"192.0.2.2,192.0.2.1", "saved as new; warning: jump 192.0.2.2,192.0.2.1 not saved: add it as a host and set it with ctrl+e", true, 3},
	} {
		t.Run(tc.jump, func(t *testing.T) {
			setup(t, "lab")
			s, err := app.Prepare(app.Request{Tenant: "lab", Target: "192.0.2.3", Name: "new", Args: []string{"-J", tc.jump}})
			if err != nil {
				t.Fatal(err)
			}
			m := &model{tenant: "lab"}
			m.setSlip("prior")
			m.saveAtLogin(s)
			checkLoginStatus(t, m, loginStatus{tc.want, tc.gen, tc.warning, false})
			if h := m.selected(); h == nil || h.Name != "new" {
				t.Fatalf("selected %+v", h)
			}
		})
	}
}

func TestSaveAtLoginChangedDefaults(t *testing.T) {
	setup(t, "lab")
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: "192.0.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	f := &config.HostsFile{Defaults: config.Preset{User: "user"}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := &model{tenant: "lab"}
	m.setSlip("prior")
	m.saveAtLogin(s)
	checkLoginStatus(t, m, loginStatus{"connected, but not saved: connection settings changed", 2, true, false})
	if s.Host != "" || m.listCfg != nil {
		t.Fatal("saved or reloaded after a failed save")
	}
}

func TestSaveAtLoginKnownHost(t *testing.T) {
	for _, tc := range []struct {
		name            string
		groups          []string
		changed, reload bool
		want            loginStatus
	}{
		{name: "unchanged", want: loginStatus{"prior", 1, true, true}},
		{name: "groups", groups: []string{"ops"}, reload: true, want: loginStatus{"added web to groups ops", 2, false, false}},
		{name: "changed", groups: []string{"ops"}, changed: true, want: loginStatus{"prior; warning: groups not added: host web changed", 2, true, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab")
			saveLoginHost(t, "192.0.2.3")
			s, err := app.Prepare(app.Request{Tenant: "lab", Target: "web", Groups: tc.groups})
			if err != nil {
				t.Fatal(err)
			}
			if tc.changed {
				saveLoginHost(t, "192.0.2.4")
			}
			m := &model{tenant: "lab"}
			m.setSlip("prior")
			m.saveAtLogin(s)
			checkLoginStatus(t, m, tc.want)
			if tc.reload {
				if h := m.selected(); h == nil || h.Name != "web" || !h.InGroup("ops") {
					t.Fatalf("selected %+v", h)
				}
			} else if m.listCfg != nil {
				t.Fatal("reloaded hosts without a change")
			}
		})
	}
}

func saveLoginHost(t *testing.T, address string) {
	t.Helper()
	f := &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: address}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
}
