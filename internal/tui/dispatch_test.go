package tui

import (
	"os"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/share"
)

func TestListPasteWarningAfterReload(t *testing.T) {
	setup(t, "lab", "other")
	m := New(Options{Tenant: "lab"}).(*model)
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m.reload("web")
	m.listKey(digitKey("yy"))
	broken := paths.HostsFile("other")
	if err := os.WriteFile(broken, []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.listKey(digitKey("p"))
	checkStatus(t, m, "warning: ssh_config generated without broken tenants: [tenant other: "+broken+": unsupported version 2]", false)
	if len(m.shown) != 2 || m.cur != 1 || m.selected().Name != "web-2" || m.yanked == nil || m.yanked.Name != "web" {
		t.Fatalf("selected %v, register %v", m.selected(), m.yanked)
	}
}

func TestOfferBeforeQueuedTenantAndTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _ := guestModel(t)
		offer := &confirm{no: func(*model) tea.Cmd { return nil }}
		m.ov = &menu{valid: func() bool { return false }}
		m.offers = []*confirm{offer}
		m.Update(openMsg{Options{Tenant: "ops", Target: "missing"}})
		if m.ov != offer || len(m.opens) != 1 || !m.openWait || m.tenant != "app1" {
			t.Fatal("queued request overtook the offer")
		}
		m.Update(digitKey("n"))
		if m.ov == nil || m.ov.title() != "new tenant" || len(m.opens) != 0 || !m.openWait {
			t.Fatal("declining the offer did not resume tenant confirmation")
		}
		_, cmd := m.Update(digitKey("y"))
		checkStatus(t, m, `host "missing" not found; use user@missing for a new address`, true)
		if m.tenant != "ops" || m.openWait || m.ov != nil || m.start.Target != "" || m.filter.Value() != "missing" {
			t.Fatal("confirmation did not finish the queued request")
		}
		if m.statusGen != 2 || m.statusTimed != 2 || cmd == nil || cmd() != (statusExpireMsg{2}) {
			t.Fatal("expected a single expiry for the target error after tenant creation")
		}
	})
}

func TestCustomPrefixBeforeListAction(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab", Prefix: "C-a"}).(*model)
	m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.prefix || m.prefixHint() != "^A" {
		t.Fatalf("prefix armed %v, hint %q", m.prefix, m.prefixHint())
	}
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if !m.prefix || m.ov != nil {
		t.Fatalf("prefix armed %v, overlay %T", m.prefix, m.ov)
	}
	m.Update(digitKey("t"))
	if m.prefix || m.ov == nil || m.ov.title() != "tenants" {
		t.Fatalf("prefix armed %v, overlay %T", m.prefix, m.ov)
	}
}

func TestStartTargetReturnsToRequestedTenant(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Target: "web"}).(*model)
	m.enterTenant("other")
	_, cmd := m.update(startMsg{})
	checkStatus(t, m, `host "web" not found; use user@web for a new address`, true)
	if cmd != nil || m.tenant != "lab" || config.CurrentTenant("") != "lab" || m.start.Target != "" {
		t.Fatalf("tenant %q, pending target %q, command %v", m.tenant, m.start.Target, cmd != nil)
	}
	if m.filter.Value() != "web" || len(m.shown) != 1 || m.selected().Name != "web1" {
		t.Fatalf("filter %q, matches %v", m.filter.Value(), m.shown)
	}
}

func TestLoginTickStopsAfterReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &connecting{}
		m := &model{conn: c, ov: c}
		_, cmd := m.Update(connTickMsg{c})
		if cmd == nil || c.frame != 1 {
			t.Fatalf("login frame %d, scheduled %v", c.frame, cmd != nil)
		}
		next := &connecting{}
		m.conn, m.ov = next, next
		tick := cmd()
		if tick != (connTickMsg{c}) {
			t.Fatalf("rescheduled tick %#v", tick)
		}
		if _, cmd := m.Update(tick); cmd != nil || c.frame != 1 || next.frame != 0 {
			t.Fatal("replaced login kept its timer alive")
		}
	})
}

func TestShareReadSchedulesOneRedraw(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{shareSrv: share.NewServer()}
		defer m.shareSrv.Close()
		start := time.Now()
		_, cmd := m.Update(shareReadMsg{})
		if cmd == nil {
			t.Fatal("no commands after share read")
		}
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) != 2 || batch[0] == nil {
			t.Fatal("expected a read watcher and a redraw timer")
		}
		tick := batch[1]()
		if tick != (shareTickMsg{}) || time.Since(start) != readLit {
			t.Fatalf("redraw %T after %v", tick, time.Since(start))
		}
		if _, cmd := m.Update(tick); cmd != nil {
			t.Fatal("redraw scheduled another command")
		}
	})
}
