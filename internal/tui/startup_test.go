package tui

import (
	"errors"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func checkStatus(t *testing.T, m *model, want string, isErr bool) {
	t.Helper()
	if m.status != want || m.isErr != isErr {
		t.Fatalf("status %q (error %v), want %q (error %v)", m.status, m.isErr, want, isErr)
	}
}

func checkQuit(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("missing quit command")
	}
	if msg := cmd(); msg != tea.Quit() {
		t.Fatalf("got %T, want tea.QuitMsg", msg)
	}
}

func TestNewRestoreErrorAndInvalidPrefix(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab", Prefix: "ctrl+i", RestoreErr: errors.New("locked")}).(*model)
	checkStatus(t, m, "restore off: locked", true)
	if m.restore != nil || m.prefixKey() != defaultPrefix || m.prefixHint() != "^B" {
		t.Fatalf("restore enabled %v, prefix %q", m.restore != nil, m.prefixHint())
	}
	m.key(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if !m.prefix {
		t.Fatal("default prefix did not arm")
	}
}

func answerTenant(t *testing.T, m *model, answer string) tea.Cmd {
	t.Helper()
	c, ok := m.ov.(*confirm)
	if !ok || c.title() != "new tenant" || !slices.Equal(c.text, []string{`Tenant "ops" does not exist. Create it? [y/N]`}) {
		t.Fatalf("tenant prompt: %#v", m.ov)
	}
	if app.TenantExists("ops") {
		t.Fatal("created tenant before confirmation")
	}
	if answer == "conflict" {
		if err := app.CreateTenant("ops"); err != nil {
			t.Fatal(err)
		}
		answer = "y"
	}
	_, cmd := m.update(digitKey(answer))
	if m.ov != nil {
		t.Fatalf("overlay after answer: %T", m.ov)
	}
	return cmd
}

func TestNewTenantAnswers(t *testing.T) {
	for _, answer := range []string{"y", "n", "conflict"} {
		t.Run(answer, func(t *testing.T) {
			setup(t, "lab")
			if err := app.UseTenant("lab"); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "ops", Target: "missing"}).(*model)
			cmd := answerTenant(t, m, answer)
			if answer == "y" {
				if cmd != nil || config.CurrentTenant("") != "ops" || m.start.Target != "" || m.filter.Value() != "missing" {
					t.Fatal("startup target did not resume in ops")
				}
				checkStatus(t, m, `host "missing" not found; use user@missing for a new address`, true)
				return
			}
			checkQuit(t, cmd)
			if config.CurrentTenant("") != "lab" || m.start.Target != "missing" || m.conn != nil {
				t.Fatal("quit changed tenant or started the target")
			}
			if answer == "conflict" {
				checkStatus(t, m, "tenant ops already exists", true)
			} else if app.TenantExists("ops") || m.status != "" {
				t.Fatalf("declining created a tenant or set status %q", m.status)
			}
		})
	}
}

func TestOpenNowTenantAnswers(t *testing.T) {
	for _, answer := range []string{"y", "conflict"} {
		t.Run(answer, func(t *testing.T) {
			m, mk := guestModel(t)
			tb := mk("db", m.tenant)
			m.switchTab(m.tabIndex(tb))
			o := Options{Tenant: "ops", Filter: "web"}
			if cmd := m.openNow(o); cmd != nil || m.tenant != "app1" || m.filter.Value() != "" {
				t.Fatal("request started before confirmation")
			}
			if cmd := answerTenant(t, m, answer); cmd != nil {
				t.Fatal("unexpected command after confirmation")
			}
			if config.CurrentTenant("") != m.tenant {
				t.Fatal("remembered tenant disagrees with active tenant")
			}
			if answer == "conflict" {
				checkStatus(t, m, "tenant ops already exists", true)
				if m.tenant != "app1" || m.tab() != tb || m.filter.Value() != "" || m.start.Tenant != "app1" {
					t.Fatal("failed creation continued the request")
				}
				return
			}
			checkStatus(t, m, "created tenant ops", false)
			if m.tenant != "ops" || m.active != 0 || m.filter.Value() != "web" || m.start.Filter != "web" {
				t.Fatal("new tenant did not resume the filter request")
			}
		})
	}
}

func TestOpenNowWithOverlay(t *testing.T) {
	m, _ := guestModel(t)
	u := &menu{ttl: "tools"}
	m.ov = u
	cmd := m.openNow(Options{Tenant: "app2", Target: "db", Filter: "web"})
	checkStatus(t, m, "sx db: close the open window first", true)
	if cmd != nil || m.ov != u || m.tenant != "app1" || m.start.Tenant != "app1" || m.filter.Value() != "" || m.conn != nil {
		t.Fatal("request changed the window, tenant or target")
	}
}

func TestOpenNowListAndFilter(t *testing.T) {
	m, mk := guestModel(t)
	tb := mk("db", m.tenant)
	for _, name := range []string{"db", "web1", "web2"} {
		if err := app.AddHost(m.tenant, config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	m.reload("web2")
	m.top = 1
	m.switchTab(m.tabIndex(tb))
	if cmd := m.openNow(Options{}); cmd != nil || m.active != 0 || m.cur != 2 || m.top != 1 || m.start.Tenant != "" {
		t.Fatalf("plain open: tab %d, cursor %d, top %d, start %+v", m.active, m.cur, m.top, m.start)
	}
	m.switchTab(m.tabIndex(tb))
	m.search(true)
	if cmd := m.openNow(Options{Filter: "web"}); cmd != nil || m.active != 0 || m.typing || m.filter.Focused() {
		t.Fatal("filter request did not return to list navigation")
	}
	if m.filter.Value() != "web" || m.cur != 0 || m.top != 0 || len(m.shown) != 2 || m.selected().Name != "web1" {
		t.Fatalf("filter %q, cursor %d, top %d, shown %v", m.filter.Value(), m.cur, m.top, m.shown)
	}
}
