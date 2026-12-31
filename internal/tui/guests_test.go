package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

// mkSession is a pane with a local shell session named host, as guestModel
// builds the panes of its tabs.
func mkSession(t *testing.T, host, tenant string) *pane {
	t.Helper()
	s, err := app.Prepare(app.Request{Tenant: tenant, Local: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Host = host
	s.Result = app.Result{Authed: true}
	p := &pane{s: s, scr: newScreen(20, 5), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	t.Cleanup(p.scr.close)
	return p
}

func guestModel(t *testing.T) (*model, func(name, tenant string) *tab) {
	t.Helper()
	setup(t, "global", "app1", "app2")
	m := New(Options{Tenant: "app1"}).(*model)
	m.w, m.h, m.sized = 100, 21, true
	mk := func(name, tenant string) *tab {
		p := mkSession(t, name, tenant)
		tb := &tab{name: name, tenant: tenant, root: &node{p: p}, focus: p, num: m.nextTabNum(tenant)}
		p.t = tb
		m.insertTab(tb)
		return tb
	}
	return m, mk
}

// pickGuest runs the item of the prefix g menu whose label holds s.
func pickGuest(t *testing.T, m *model, s string) {
	t.Helper()
	if m.prefixCmd(digitKey("g")); m.ov == nil {
		t.Fatalf("prefix g opened no menu: %q", m.status)
	}
	u := m.ov.(*menu)
	for _, it := range u.items {
		if it.run != nil && strings.Contains(it.label, s) {
			m.close(u)
			it.run(m)
			return
		}
	}
	t.Fatalf("no %q in the guest menu", s)
}

func size(p *pane) (int, int) { return p.scr.size() }

// TestGuestPane: prefix g shows a pane of another tenant's tab on the right
// of the current tab, in several tabs at once; the pane keeps its home tab
// and takes the size of the tab on screen.
func TestGuestPane(t *testing.T) {
	m, mk := guestModel(t)
	home, web, db := mk("agent", "global"), mk("web", "app1"), mk("db", "app2")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))

	m.prefixCmd(digitKey("g"))
	u := m.ov.(*menu)
	var labels []string
	for _, it := range u.items {
		labels = append(labels, it.label)
	}
	want := []string{"app2", "└ 1 db", "global", "└ 1 agent", "+ a local shell in a new tab"}
	if !slices.Equal(labels, want) || u.cur != 1 {
		t.Fatalf("menu %q cur %d, want %q cur 1", labels, u.cur, want)
	}
	if u.next(1, 1) != 3 || u.next(3, -1) != 1 || u.next(4, 1) != 1 {
		t.Fatal("the menu cursor stops on headings")
	}
	m.close(u)

	pickGuest(t, m, "agent")
	if agent.t != home || home.root.p != agent || web.root.find(agent) == nil || web.focus != agent || m.tab() != web {
		t.Fatalf("guest: home %v web root %v focus %v", agent.t, web.root.panes(), web.focus)
	}
	if w, h := size(agent); w != 40 || h != 20 {
		t.Fatalf("guest size in web %dx%d, want 40x20", w, h)
	}
	if w, _ := size(web.root.panes()[0]); w != 59 {
		t.Fatalf("web width %d, want 59", w)
	}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⧉ web") || !strings.Contains(bar, "⧉ from global 1 agent") {
		t.Fatalf("web bar %q", bar)
	}
	m.relayout(home)
	if w, _ := size(agent); w != 40 {
		t.Fatalf("a hidden tab resized the guest on screen to %d", w)
	}
	if m.paneOutput(agent); home.activity {
		t.Fatal("output of a guest on screen marks its home tab")
	}

	m.switchTab(m.tabIndex(db))
	if m.prefixCmd(digitKey("g")); m.ov.(*menu).items[m.ov.(*menu).cur].label != "└ 1 agent" {
		t.Fatal("the menu does not start at the last guest")
	}
	m.close(m.ov)
	pickGuest(t, m, "agent")
	if len(m.guestTabs(agent)) != 2 {
		t.Fatalf("agent is a guest of %d tabs", len(m.guestTabs(agent)))
	}
	if m.prefixCmd(digitKey("s")); agent.sync {
		t.Fatalf("multi-input on a guest: sync %v status %q", agent.sync, m.status)
	}
	m.prefixCmd(digitKey("a"))
	if dbp := db.own()[0]; dbp.sync || agent.sync {
		t.Fatal("multi-input marked a guest or a single own pane")
	}
	if tg := db.targets(); len(tg) != 1 || tg[0] != agent {
		t.Fatalf("keys of the guest go to %v", tg)
	}

	m.switchTab(m.tabIndex(home))
	if w, h := size(agent); w != 100 || h != 20 {
		t.Fatalf("agent at home %dx%d, want 100x20", w, h)
	}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⧉ agent") || !strings.Contains(bar, "⧉ also in 2 tabs") {
		t.Fatalf("home bar %q", bar)
	}
	if home.done() || len(home.own()) != 1 || len(db.own()) != 1 || len(m.allPanes()) != 3 {
		t.Fatal("guests count as panes of their guest tabs")
	}

	snap := m.snapshot()
	for _, st := range snap.Tabs {
		if n := len(st.Root.Panes()); n != 1 {
			t.Fatalf("saved tab %s has %d panes, guests saved", st.Name, n)
		}
	}

	m.switchTab(m.tabIndex(web))
	if w, _ := size(agent); w != 40 {
		t.Fatalf("guest size back in web %d", w)
	}
	m.prefixCmd(digitKey("g"))
	if u := m.ov.(*menu); u.items[u.cur].label != "└ 1 agent ✓" {
		t.Fatalf("prefix g on the guest starts at %q", u.items[u.cur].label)
	}
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if web.root.find(agent) != nil || web.root.p == nil || web.focus != web.root.p || m.ov != nil {
		t.Fatalf("prefix g enter on the guest: root %v focus %v", web.root.panes(), web.focus)
	}
	if home.root.p != agent || db.root.find(agent) == nil {
		t.Fatal("hiding the guest in web took it from elsewhere")
	}
}

// TestGuestClose: a pane that closes leaves its guest tabs too; a tab whose
// own panes have all closed goes even with guests in it; x on a guest only
// hides it.
func TestGuestClose(t *testing.T) {
	m, mk := guestModel(t)
	home, web, db := mk("agent", "global"), mk("web", "app1"), mk("db", "app2")
	agent, dbp := home.root.p, db.root.p
	m.switchTab(m.tabIndex(web))
	pickGuest(t, m, "agent")
	pickGuest(t, m, "db")
	if len(web.guests()) != 2 || web.focus != dbp || web.root.b.wide || web.root.b.a.p != agent {
		t.Fatalf("second guest is not below the first: %v", web.root.panes())
	}

	if m.prefixCmd(digitKey("x")); m.ov != nil || web.root.find(dbp) != nil || db.root.p != dbp {
		t.Fatalf("x on a guest: overlay %T, still in web %v", m.ov, web.root.find(dbp) != nil)
	}

	agent.done = true
	m.closePane(agent)
	if web.root.find(agent) != nil || m.tabIndex(home) > 0 || m.tab() != web {
		t.Fatal("a closed pane stays a guest")
	}

	m.addGuest(web, dbp)
	m.closePane(web.own()[0])
	if m.tabIndex(web) > 0 || m.tabIndex(db) < 0 || db.root.p != dbp {
		t.Fatal("a tab with only guests left stays, or took the guest along")
	}
}

// TestGuestReconnect: a reconnected pane takes its place in its guest tabs
// too, and a reconnect from a guest tab stays there.
func TestGuestReconnect(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	old := home.root.p
	m.switchTab(m.tabIndex(web))
	pickGuest(t, m, "agent")
	old.done = true

	s, err := app.Prepare(app.Request{Tenant: "global", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	p := &pane{s: s, scr: newScreen(20, 5), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	defer p.scr.close()
	m.replacePane(old, home.root.find(old), p)
	if home.root.p != p || p.t != home || web.root.find(p) == nil || web.focus != p || m.guest != p {
		t.Fatal("the new session did not take the guest's place")
	}
	if m.tab() != web {
		t.Fatalf("reconnecting a guest left its tab for %v", m.tab())
	}
	if w, _ := size(p); w != 40 {
		t.Fatalf("reconnected guest width %d, want 40", w)
	}
}

// TestGuestSizeBack: the home tab gives a pane its size back after the
// guest is hidden or after the guest tab closes.
func TestGuestSizeBack(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	pickGuest(t, m, "agent")
	m.prefixCmd(digitKey("x"))
	m.switchTab(m.tabIndex(home))
	if w, _ := size(agent); w != 100 {
		t.Fatalf("after hiding the guest: width %d at home, want 100", w)
	}

	other := mk("other", "global")
	m.switchTab(m.tabIndex(other))
	m.addGuest(other, agent)
	m.closePane(other.own()[0])
	if m.tab() != home {
		t.Fatalf("closing the guest tab shows %v", m.tab())
	}
	if w, _ := size(agent); w != 100 {
		t.Fatalf("after closing the guest tab: width %d at home, want 100", w)
	}
}

// TestGuestMultiInput: a tab marks its own panes for multi-input, never a
// guest, and needs two of its own.
func TestGuestMultiInput(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	m.prefixCmd(digitKey("a"))
	if web.own()[0].sync || agent.sync {
		t.Fatal("multi-input with a single own pane")
	}

	s, err := app.Prepare(app.Request{Tenant: "app1", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	q := &pane{s: s, scr: newScreen(20, 5), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	defer q.scr.close()
	web.split(web.own()[0], q, false)
	web.focus = agent
	if m.prefixCmd(digitKey("s")); agent.sync || !strings.Contains(m.status, "guest") {
		t.Fatalf("s on a guest: sync %v status %q", agent.sync, m.status)
	}
	m.prefixCmd(digitKey("a"))
	if !web.own()[0].sync || !q.sync || agent.sync {
		t.Fatal("a on a guest does not mark the own panes only")
	}
	m.prefixCmd(digitKey("a"))
	agent.sync = true
	m.prefixCmd(digitKey("a"))
	if m.status != "multi-input: 2 panes, not this one" {
		t.Fatalf("guest status: %q", m.status)
	}
	if got := web.targets(); len(got) != 1 || got[0] != agent {
		t.Fatalf("guest targets: %v", got)
	}
	m.prefixCmd(digitKey("z"))
	if bar := ansi.Strip(m.barRight()); strings.Contains(bar, "≡") {
		t.Fatalf("zoomed guest shows multi-input: %q", bar)
	}
	m.prefixCmd(digitKey("o"))
	m.prefixCmd(digitKey("z"))
	m.Update(statusExpireMsg{gen: m.statusGen})
	if bar := ansi.Strip(m.tabBar()); !web.zoom || !strings.Contains(bar, "≡ ⌨") || len(web.targets()) != 2 {
		t.Fatalf("zoomed multi-input: %q", bar)
	}
	m.prefixCmd(digitKey("s"))
	if bar := ansi.Strip(m.barRight()); strings.Contains(bar, "≡") || len(web.targets()) != 1 {
		t.Fatalf("unmarked focus shows multi-input: %q", bar)
	}
}

// TestGuestTile: tiling a tab lays out the panes of its own and keeps the
// guests as the right column addGuest built.
func TestGuestTile(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	q := mkSession(t, "db", "app1")
	web.split(web.own()[0], q, true)
	web.split(q, mkSession(t, "cache", "app1"), false)

	web.tile()
	m.relayout(web)

	if len(web.own()) != 3 || len(web.guests()) != 1 {
		t.Fatalf("own %d guests %d, want 3 and 1", len(web.own()), len(web.guests()))
	}
	if r := m.areas(web)[agent]; r.x != m.w-40 || r.w != 40 {
		t.Fatalf("guest area %+v, want x %d w 40", r, m.w-40)
	}
}

// TestGuestSplit: a new pane of a tab whose focus is a guest joins the
// tab's own panes on the left; the guest stays the right column.
func TestGuestSplit(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	if web.focus != agent {
		t.Fatal("the new guest is not focused")
	}
	q := mkSession(t, "db", "app1")
	q.t = web
	web.split(web.splitAt(), q, true)
	m.relayout(web)

	a := m.areas(web)
	if r := a[agent]; r.x+r.w != m.w || r.w < 30 {
		t.Fatalf("guest area %+v, want the right column", r)
	}
	if r := a[q]; r.x >= a[agent].x {
		t.Fatalf("new pane %+v not left of the guest %+v", r, a[agent])
	}
	if n := m.tabsUsing("global"); n != 1 {
		t.Fatalf("tenant global is used by %d tabs, want its own one", n)
	}
}

// TestPaneOutputZoom: output of a pane hidden by the zoom of the shown tab
// marks no tab, as a switch to that tab could not clear the dot.
func TestPaneOutputZoom(t *testing.T) {
	p1, p2 := mkPane("web1", false, 0), mkPane("web2", false, 0)
	defer p1.scr.close()
	defer p2.scr.close()
	tb := &tab{name: "web1", num: 1, root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	p1.t, p2.t = tb, tb
	m := &model{w: 120, h: 20, sized: true, tabs: []*tab{tb}, active: 1}
	tb.zoom = true

	if cmd := m.paneOutput(p2); cmd == nil {
		t.Fatal("output of a pane behind the zoom was not taken")
	}
	if tb.activity {
		t.Fatal("output of a pane behind the zoom marked the tab")
	}
	if bar := ansi.Strip(m.tabBar()); strings.Contains(bar, "•") {
		t.Fatalf("tab bar %q", bar)
	}
}

// TestShareGuest: prefix A shares the focused guest as a pane of its home
// tab and, in a tab with a single pane of its own, that pane, both without
// the menu; two own panes still offer it.
func TestShareGuest(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	t.Cleanup(func() {
		if m.shareSrv != nil {
			m.shareSrv.Close()
		}
	})

	m.prefixCmd(digitKey("A"))
	if _, ok := m.ov.(*menu); ok {
		t.Fatal("the focused guest went to the share menu")
	}
	a := m.shareOf(agent)
	if a == nil {
		t.Fatalf("no share of the guest started: %q", m.status)
	}
	if a.t != home || a.p != agent {
		t.Fatalf("the guest is shared as pane %v of tab %v", a.p, a.t)
	}

	m.tab().focus = web.own()[0]
	m.prefixCmd(digitKey("A"))
	if _, ok := m.ov.(*menu); ok {
		t.Fatal("one own pane and a guest went to the share menu")
	}
	if a := m.shareOf(web.own()[0]); a == nil {
		t.Fatalf("no share of the own pane started: %q", m.status)
	} else if a.t != web || a.p != web.own()[0] {
		t.Fatalf("the own pane is shared as pane %v of tab %v", a.p, a.t)
	}

	for _, a := range slices.Clone(m.shares) {
		m.stopShare(a, "")
	}
	web.split(web.own()[0], mkSession(t, "db", "app1"), true)
	m.prefixCmd(digitKey("A"))
	u, ok := m.ov.(*menu)
	if !ok {
		t.Fatalf("two own panes: overlay %T, want a menu", m.ov)
	}
	if !strings.Contains(u.items[1].label, "all 2 panes") {
		t.Fatalf("tab item %q", u.items[1].label)
	}
}

func TestGuestLabelKeepsFocusedMultiInput(t *testing.T) {
	m, mk := guestModel(t)
	home := mk("web", "app1")
	other := mk("guest-observation-panel-qa-east", "app1")
	p := home.focus
	home.split(p, mkSession(t, "db", "app1"), true)
	m.addGuest(other, p)
	m.switchTab(m.tabIndex(home))
	home.focus = p
	m.prefixCmd(digitKey("a"))
	m.prefixCmd(digitKey("z"))
	m.Update(statusExpireMsg{gen: m.statusGen})
	for _, width := range []int{140, 80, 42} {
		m.w = width
		bar := ansi.Strip(m.tabBar())
		if !strings.Contains(bar, "⧉ also in") || !strings.Contains(bar, "≡ ⌨") || ansi.StringWidth(bar) != width {
			t.Errorf("width %d: %q", width, bar)
		}
	}
	m.startShare(home, p)
	defer m.shareSrv.Close()
	m.prefix = true
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "◉ AI") || !strings.Contains(bar, "≡ ⌨") || ansi.StringWidth(bar) != m.w {
		t.Fatalf("sharing at width %d: %q", m.w, bar)
	}
}

func TestGuestBorderForSharedHomeTab(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	m.shares = []*agentShare{{t: home, ids: map[*pane]int{agent: 1}}}

	ar := m.areas(web)
	r := ar[agent]
	if !m.sharedArea(ar)(r.x-1, r.y) {
		t.Fatal("guest of a shared tab has no shared border")
	}
}

func TestGuestIndicatorTracksVisibility(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	p := home.root.p
	if m.twofold(home) || m.twofold(web) {
		t.Fatal("tabs without guests are marked")
	}
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, p)
	if !m.twofold(home) || !m.twofold(web) {
		t.Fatal("home or guest tab is not marked")
	}
	m.hideGuest(web, p)
	if m.twofold(home) || m.twofold(web) {
		t.Fatal("tabs remain marked after the guest is hidden")
	}
}

func BenchmarkTabPartsWithoutGuests(b *testing.B) {
	for _, n := range []int{10, 100, 500} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m := &model{tenant: "global"}
			for i := range n {
				p := &pane{}
				t := &tab{tenant: "global", num: i + 1, name: "host", root: &node{p: p}, focus: p}
				p.t = t
				m.tabs = append(m.tabs, t)
			}
			b.ResetTimer()
			for range b.N {
				m.tabParts()
			}
		})
	}
}

// menuItemIndex finds the menu item whose label holds s.
func menuItemIndex(t *testing.T, u *menu, s string) int {
	t.Helper()
	for i, it := range u.items {
		if it.run != nil && strings.Contains(it.label, s) {
			return i
		}
	}
	t.Fatalf("no %q in the menu %v", s, u.items)
	return -1
}

// TestGuestPin: prefix G opens the guest list and pins the chosen pane in
// every session tab, also in new ones; x and Enter leave a pinned guest,
// choosing it in the G list again unpins it.
func TestGuestPin(t *testing.T) {
	m, mk := guestModel(t)
	home, web, db := mk("agent", "global"), mk("web", "app1"), mk("db", "app2")
	agent, dbp := home.root.p, db.root.p
	m.switchTab(m.tabIndex(web))
	pickGuest(t, m, "agent")
	if web.focus != agent {
		t.Fatal("the guest is not focused")
	}

	m.prefixCmd(digitKey("G"))
	u, ok := m.ov.(*menu)
	if !ok || u.ttl != "pin a pane in every tab" {
		t.Fatalf("prefix G opened %T, want the pin menu", m.ov)
	}
	u.cur = menuItemIndex(t, u, "agent")
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.isPinned(agent) {
		t.Fatalf("prefix G did not pin: status %q", m.status)
	}
	if home.root.p != agent || home.root.find(agent) == nil || web.root.find(agent) == nil || db.root.find(agent) == nil {
		t.Fatal("the pinned pane is not in every tab")
	}
	if web.focus != agent || db.focus != dbp {
		t.Fatalf("focus after pin: web %v db %v", web.focus, db.focus)
	}
	if w, h := size(agent); w != 40 || h != 20 {
		t.Fatalf("pinned guest in web %dx%d, want 40x20", w, h)
	}
	noTabMark := func() {
		for _, part := range m.tabParts()[1:] {
			if strings.Contains(ansi.Strip(part), "⧉") {
				t.Fatalf("tab %q is marked for a pinned pane", ansi.Strip(part))
			}
		}
	}
	noTabMark()
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⧉ pinned · from global 1 agent") {
		t.Fatalf("web bar %q", bar)
	}

	m.prefixCmd(digitKey("g"))
	u = m.ov.(*menu)
	if !strings.Contains(u.items[menuItemIndex(t, u, "agent")].label, pinMark) {
		t.Fatalf("the pinned item is %q", u.items[menuItemIndex(t, u, "agent")].label)
	}
	m.close(u)

	m.switchTab(m.tabIndex(db))
	if w, _ := size(agent); w != 40 {
		t.Fatalf("pinned guest in db %d, want 40", w)
	}
	noTabMark()
	m.switchTab(m.tabIndex(home))
	if w, _ := size(agent); w != 100 {
		t.Fatalf("pinned guest at home %d, want 100", w)
	}
	noTabMark()
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⧉ pinned in every tab") {
		t.Fatalf("home bar %q", bar)
	}

	m.prefixCmd(digitKey("g"))
	u = m.ov.(*menu)
	hasPin := false
	for _, it := range u.items {
		hasPin = hasPin || it.label == "pinned in every tab"
	}
	if !hasPin {
		t.Fatalf("the home tab menu %v lacks the pinned section", u.items)
	}
	if idx := menuItemIndex(t, u, "agent"); !strings.Contains(u.items[idx].label, pinMark) {
		t.Fatalf("the home tab pinned item is %q", u.items[idx].label)
	}
	m.close(u)

	// a new tab gets the pinned guest too
	nt := &tab{name: "new", tenant: "app1", num: m.nextTabNum("app1")}
	np := mkSession(t, "new", "app1")
	nt.root, nt.focus = &node{p: np}, np
	np.t = nt
	m.insertTab(nt)
	m.addPinnedGuests(nt)
	m.relayout(nt)
	if nt.root.find(agent) == nil || nt.focus != np || len(nt.guests()) != 1 {
		t.Fatalf("new tab panes %v focus %v", nt.root.panes(), nt.focus)
	}
	m.dropTab(nt)

	m.switchTab(m.tabIndex(web))
	m.prefixCmd(digitKey("x"))
	if m.ov != nil || web.root.find(agent) == nil || !strings.Contains(m.status, "pinned") {
		t.Fatalf("x on a pinned guest: overlay %T, still %v, status %q", m.ov, web.root.find(agent) != nil, m.status)
	}
	web.focus = web.own()[0]
	m.prefixCmd(digitKey("g"))
	u = m.ov.(*menu)
	u.cur = menuItemIndex(t, u, "agent")
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if web.root.find(agent) == nil || web.focus != agent || !strings.Contains(m.status, "pinned") {
		t.Fatalf("enter on a pinned guest: still %v, focus %v, status %q", web.root.find(agent) != nil, web.focus, m.status)
	}

	m.prefixCmd(digitKey("G"))
	u = m.ov.(*menu)
	u.cur = menuItemIndex(t, u, "agent")
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.isPinned(agent) || web.root.find(agent) != nil || db.root.find(agent) != nil {
		t.Fatal("unpin left the guest in the tabs")
	}
	if home.root.p != agent || !strings.Contains(m.status, "unpinned") {
		t.Fatalf("unpin touched the home tab or status %q", m.status)
	}
}

// TestGuestPinCloseAndReconnect: closing a pinned pane unpins it, and a
// reconnect takes its pinned place in every tab.
func TestGuestPinCloseAndReconnect(t *testing.T) {
	m, mk := guestModel(t)
	home, web, db := mk("agent", "global"), mk("web", "app1"), mk("db", "app2")
	old := home.root.p
	m.switchTab(m.tabIndex(web))
	m.pinGuest(old)
	if !m.isPinned(old) || web.root.find(old) == nil || db.root.find(old) == nil {
		t.Fatal("pinGuest did not pin in every tab")
	}

	old.done = true
	s, err := app.Prepare(app.Request{Tenant: "global", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	p := &pane{s: s, scr: newScreen(20, 5), gone: make(chan struct{}), shown: make(chan struct{}, 1)}
	defer p.scr.close()
	m.replacePane(old, home.root.find(old), p)
	if !m.isPinned(p) || m.isPinned(old) || web.root.find(p) == nil || db.root.find(p) == nil {
		t.Fatal("the reconnected pane did not stay pinned")
	}

	m.closePane(p)
	if m.isPinned(p) || web.root.find(p) != nil || db.root.find(p) != nil {
		t.Fatal("a closed pinned pane stays a guest")
	}
}

// TestGuestPinMenuZoom: choosing a pinned guest in the g menu of a zoomed
// tab focuses it and resizes it to the whole tab.
func TestGuestPinMenuZoom(t *testing.T) {
	m, mk := guestModel(t)
	home, web := mk("agent", "global"), mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	m.addGuest(web, agent)
	m.pinGuest(agent)
	web.zoom = true
	web.focus = web.own()[0]
	m.relayout(web)

	m.prefixCmd(digitKey("g"))
	u := m.ov.(*menu)
	u.cur = menuItemIndex(t, u, "agent")
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if web.focus != agent {
		t.Fatal("the pinned guest is not focused")
	}
	if w, h := size(agent); w != 100 || h != 20 {
		t.Fatalf("the focused pinned guest is %dx%d, want 100x20", w, h)
	}
}

// TestGuestPinMenuStaleHomeItem: a pinned pane that closes while the g menu
// of its home tab is open does not take focus when its stale item is chosen.
func TestGuestPinMenuStaleHomeItem(t *testing.T) {
	m, mk := guestModel(t)
	home := mk("agent", "global")
	agent := home.root.p
	other := mkSession(t, "other", "global")
	home.split(agent, other, true)
	other.t = home
	m.switchTab(m.tabIndex(home))
	m.pinGuest(agent)
	m.prefixCmd(digitKey("g"))
	u := m.ov.(*menu)
	idx := menuItemIndex(t, u, "agent")
	agent.done = true
	m.closePane(agent)
	if home.root.find(agent) != nil || home.root.find(other) == nil {
		t.Fatal("close setup")
	}
	u.cur = idx
	u.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if home.focus != other || home.root.find(home.focus) == nil {
		t.Fatalf("stale item set focus to %v", home.focus)
	}
}

func TestGuestMarkKeepsPassthroughHint(t *testing.T) {
	m, mk := guestModel(t)
	m.w = 80
	home := mk("agent-assistant-with-a-very-long-name", "global")
	web := mk("web", "app1")
	agent := home.root.p
	m.switchTab(m.tabIndex(web))
	pickGuest(t, m, "agent-assistant-with-a-very-long-name")
	m.pinGuest(agent)
	if web.root.find(agent) == nil {
		t.Fatal("pinned guest missing")
	}
	m.Update(statusExpireMsg{m.statusGen})
	web.focus = agent
	agent.passthrough = true
	bar := ansi.Strip(m.tabBar())
	if !strings.Contains(bar, "F12 back") {
		t.Fatalf("passthrough hint hidden: %q", bar)
	}
}
