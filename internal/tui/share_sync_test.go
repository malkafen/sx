package tui

import (
	"net/http"
	"slices"
	"strconv"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/share"
)

func startTestShare(t *testing.T, m *model, tab *tab, p *pane) *agentShare {
	t.Helper()
	n := len(m.shares)
	m.startShare(tab, p)
	if len(m.shares) != n+1 {
		t.Fatalf("start share: %s", m.status)
	}
	return m.shares[n]
}

type sharedPaneInfo struct {
	Pane             int
	Host, Tab, State string
}

func checkSharedPanes(t *testing.T, a *agentShare, what string, want ...sharedPaneInfo) {
	t.Helper()
	var reply struct {
		Shared string
		Panes  []sharedPaneInfo
	}
	status := get(t, a.sh.URL()+"panes", &reply)
	if status != http.StatusOK || reply.Shared != what || !slices.Equal(reply.Panes, want) {
		t.Fatalf("panes: %d %+v, want %q %+v", status, reply, what, want)
	}
}

func TestShareTabMembership(t *testing.T) {
	m, mk := guestModel(t)
	web, other := mk("web", "app1"), mk("guest", "global")
	first, second := web.focus, mkSession(t, "db", "app1")
	web.split(first, second, true)
	m.addGuest(web, other.focus)
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	checkSharedPanes(t, a, "app1: tab 1 web",
		sharedPaneInfo{1, "web", "1 web", "live"}, sharedPaneInfo{2, "db", "1 web", "live"})
	if len(other.focus.scr.shared) != 0 {
		t.Fatal("subscribed to a guest pane")
	}

	old := a.sources[second]
	web.remove(second)
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 web", sharedPaneInfo{1, "web", "1 web", "live"})
	if _, ok := a.ids[second]; ok || a.sources[second] != nil || !old.released || len(second.scr.shared) != 0 {
		t.Fatal("removed pane kept its ID or source")
	}
	replacement := mkSession(t, "logs", "app1")
	web.split(first, replacement, true)
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 web",
		sharedPaneInfo{1, "web", "1 web", "live"}, sharedPaneInfo{3, "logs", "1 web", "live"})
}

func TestShareTabMetadata(t *testing.T) {
	m, mk := guestModel(t)
	web := mk("web", "app1")
	p := web.focus
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	a.sh.SetPanes("unchanged", nil)
	if m.syncShares() != nil {
		t.Fatal("unexpected command for unchanged tab")
	}
	checkSharedPanes(t, a, "unchanged")

	p.s.Host = "proxy"
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 web", sharedPaneInfo{1, "proxy", "1 web", "live"})
	p.done = true
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 web", sharedPaneInfo{1, "proxy", "1 web", "exited"})
	p.s = app.Restored(app.Request{Tenant: "app1", Target: "proxy"}, true)
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 web", sharedPaneInfo{1, "proxy", "1 web", "not connected"})
	web.name = "tools"
	m.syncShares()
	checkSharedPanes(t, a, "app1: tab 1 tools", sharedPaneInfo{1, "proxy", "1 tools", "not connected"})
	web.tenant = "app2"
	m.syncShares()
	checkSharedPanes(t, a, "app2: tab 1 tools", sharedPaneInfo{1, "proxy", "1 tools", "not connected"})
}

func TestSharePaneIdentity(t *testing.T) {
	ps := []share.Pane{{ID: 1, Tab: "1 web"}, {ID: 2, Tab: "1 web"}}
	other := slices.Clone(ps)
	other[1].Tab = "2 web"
	if samePanes(ps, other) {
		t.Fatal("ignored tab change")
	}
	other[1] = share.Pane{ID: 3, Tab: "1 web"}
	if samePanes(ps, other) {
		t.Fatal("ignored ID change")
	}
	if samePanes(ps, []share.Pane{ps[1], ps[0]}) {
		t.Fatal("ignored pane order")
	}
}

func TestShareTabPausedSources(t *testing.T) {
	m, mk := guestModel(t)
	web := mk("web", "app1")
	old := web.focus
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	m.pauseShare(a, true)
	extra := mkSession(t, "db", "app1")
	_, _ = extra.scr.Write([]byte("private"))
	web.split(old, extra, true)
	m.syncShares()
	prior := a.sources[old]
	next := mkSession(t, "web", "app1")
	_, _ = next.scr.Write([]byte("private"))
	next.t = web
	web.root.find(old).p = next
	m.replacePaneRefs(old, next)
	m.syncShares()
	if !prior.released || a.sources[old] != nil || a.ids[next] != 1 || a.ids[extra] != 2 {
		t.Fatal("reconnected pane lost its ID or retained the old source")
	}
	if code := get(t, a.sh.URL()+"panes", nil); code != http.StatusLocked {
		t.Fatalf("paused panes: %d", code)
	}
	m.pauseShare(a, false)
	for i, p := range []*pane{next, extra} {
		id := strconv.Itoa(i + 1)
		_, _ = p.scr.Write([]byte("\r\nfresh " + id))
		var screen struct{ Lines []string }
		code := get(t, a.sh.URL()+"screen?pane="+id, &screen)
		if code != http.StatusOK || !slices.Equal(screen.Lines, []string{share.HiddenLine, "fresh " + id}) {
			t.Errorf("pane %s: %d %q", id, code, screen.Lines)
		}
	}
}

func TestShareSyncClosesMultipleShares(t *testing.T) {
	m, mk := guestModel(t)
	web, db := mk("web", "app1"), mk("db", "app1")
	logs, tools := mk("logs", "app1"), mk("tools", "app1")
	neighbor := mkSession(t, "other", "app1")
	db.split(db.focus, neighbor, true)
	first := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	second := startTestShare(t, m, db, db.focus)
	third := startTestShare(t, m, logs, nil)
	live := startTestShare(t, m, tools, nil)
	removed := []*sharedScreen{first.sources[web.focus], second.sources[db.focus], third.sources[logs.focus]}
	active := live.sources[tools.focus]
	m.ov = &shareInfo{a: second}
	m.hold = &hold{}
	m.dropTab(web)
	db.remove(db.focus)
	db.focus = neighbor
	logs.remove(logs.focus)
	cmd := m.syncShares()
	if cmd == nil || cmd() != tea.EnableMouseCellMotion() || m.ov != nil || m.hold != nil {
		t.Fatal("stale dialog, held frame or mouse state")
	}
	if len(m.shares) != 1 || m.shares[0] != live {
		t.Fatal("expected only the live share")
	}
	checkShareSubscriptions(t, active, removed)
	for _, a := range []*agentShare{first, second, third} {
		if code := get(t, a.sh.URL()+"panes", nil); code != http.StatusNotFound {
			t.Errorf("closed share still accessible: %d", code)
		}
	}
	if code := get(t, live.sh.URL()+"panes", nil); code != http.StatusOK {
		t.Errorf("live share: %d", code)
	}
}

func checkShareSubscriptions(t *testing.T, active *sharedScreen, removed []*sharedScreen) {
	t.Helper()
	for _, src := range removed {
		if !src.released || len(src.shared) != 0 {
			t.Error("closed share kept a subscription")
		}
	}
	if active.released || !slices.Equal(active.shared, []*sharedScreen{active}) {
		t.Error("unexpected subscriptions on active screen")
	}
}
