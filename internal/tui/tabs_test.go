package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/sysstat"
)

func digitKey(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestHostListEsc(t *testing.T) {
	m, mk := guestModel(t)
	esc := tea.KeyMsg{Type: tea.KeyEsc}
	if cmd := m.key(esc); cmd != nil || m.ov != nil {
		t.Fatal("esc tried to quit without tabs")
	}
	first, second := mk("first", "app1"), mk("second", "app1")
	m.switchTab(m.tabIndex(second))
	m.switchTab(m.tabIndex(first))
	m.switchTab(0)
	m.filter.SetValue("web")
	m.toggleMark("web")
	m.Update(esc)
	if m.filter.Value() != "" || len(m.marked) != 1 || m.tab() != nil {
		t.Fatal("esc should clear the filter first")
	}
	m.Update(esc)
	if len(m.marked) != 0 || m.tab() != nil {
		t.Fatal("esc should clear marks before leaving the list")
	}
	m.Update(esc)
	if m.tab() != first || m.ov != nil {
		t.Fatal("esc did not return to the last viewed tab")
	}
	m.switchTab(0)
	m.dropTab(first)
	m.Update(esc)
	if m.tab() != second {
		t.Fatal("esc did not skip the closed tab")
	}
	m.switchTab(0)
	m.enterTenant("app2")
	m.Update(esc)
	if m.tab() != nil || m.ov != nil || m.tenant != "app2" {
		t.Fatal("esc left the current tenant's host list")
	}
}

func TestSwitchTabCancelsSplit(t *testing.T) {
	m, mk := guestModel(t)
	first, second := mk("first", "app1"), mk("second", "app1")
	m.switchTab(m.tabIndex(second))
	m.prefixCmd(digitKey("%"))
	if m.picking == nil || m.tab() != nil {
		t.Fatal("split picker did not open")
	}
	m.prefixCmd(digitKey("1"))
	if m.tab() != first || m.picking != nil || strings.Contains(m.status, "choose the host") {
		t.Fatalf("switched with pending split: %v, status %q", m.picking, m.status)
	}
	m.prefixCmd(digitKey("0"))
	if m.tab() != nil || m.picking != nil {
		t.Fatal("host list still targets the old split")
	}
}

func TestSplitPickerTargetCloses(t *testing.T) {
	m, mk := guestModel(t)
	other, target := mk("other", "app1"), mk("target", "app1")
	m.switchTab(m.tabIndex(target))
	m.prefixCmd(digitKey("%"))
	m.dropTab(other)
	if m.picking == nil || m.picking.t != target {
		t.Fatal("closing another tab cancelled the split")
	}
	m.dropTab(target)
	if m.picking != nil || m.tab() != nil || strings.Contains(m.status, "choose the host") {
		t.Fatal("split picker stayed open after its target closed")
	}
	if view := ansi.Strip(m.View()); strings.Contains(view, "new pane in") || !strings.Contains(view, "enter connect") {
		t.Fatal("host list did not return to its normal hints")
	}
}

func TestFastKeysEnterModal(t *testing.T) {
	m, mk := guestModel(t)
	tb := mk("web", "app1")
	m.switchTab(m.tabIndex(tb))
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.Update(digitKey(",-new"))
	p, ok := m.ov.(*prompt)
	if !ok {
		t.Fatalf("rename overlay %T", m.ov)
	}
	if p.in.Value() != "web-new" {
		t.Fatalf("rename input %q, want web-new", p.in.Value())
	}

	m.ov = nil
	m.switchTab(0)
	m.Update(digitKey("?q"))
	if m.ov != nil {
		t.Fatalf("help did not receive q: overlay %T", m.ov)
	}
}

func TestSSHQuestionWaitsForOpenWindow(t *testing.T) {
	for _, window := range []string{"form", "master"} {
		t.Run(window, func(t *testing.T) {
			m, mk := guestModel(t)
			tb := mk("web", "app1")
			c := &connecting{label: "web", asked: map[string]bool{}}
			tb.focus.c = c
			if window == "form" {
				m.ov = newHostForm("new host", "app1", "", config.Host{Name: "draft"})
			} else {
				m.conn = &connecting{label: "other"}
				m.ov = newPrompt("master password", "password", true)
			}
			old := m.ov
			m.Update(connEventMsg{c, app.Event{Prompt: &app.Prompt{Text: "PIN:", Kind: app.PromptSecret}}})
			if m.ov != old || len(m.asks) != 1 {
				t.Fatalf("window replaced by %T; %d questions waiting", m.ov, len(m.asks))
			}
			m.close(old)
			m.showAsk()
			if p, ok := m.ov.(*prompt); !ok || p.label != "PIN" {
				t.Fatalf("waiting question: %T", m.ov)
			}
		})
	}
}

// TestTabRenumber: with renumber_tabs the tabs after a closed one move down
// a number, and a new tab comes last.
func TestTabRenumber(t *testing.T) {
	m := &model{renumber: true}
	var ts []*tab
	for range 5 {
		tb := &tab{name: "t", root: &node{p: &pane{}}, num: m.nextTabNum("")}
		m.insertTab(tb)
		ts = append(ts, tb)
	}
	m.switchTab(5)
	m.dropTab(ts[3]) // tab 4
	if ts[4].num != 4 || m.tab() != ts[4] {
		t.Fatalf("tab 5 has number %d after closing 4", ts[4].num)
	}
	if m.prefixCmd(digitKey("2")); m.tab() != ts[1] {
		t.Fatal("prefix 2 lost tab 2")
	}
	if m.prefixCmd(digitKey("4")); m.tab() != ts[4] {
		t.Fatal("prefix 4 does not reach the former tab 5")
	}
	m.dropTab(ts[0])
	if ts[1].num != 1 || ts[4].num != 3 || m.nextTabNum("") != 4 {
		t.Fatalf("numbers after closing tab 1: %d %d, next %d", ts[1].num, ts[4].num, m.nextTabNum(""))
	}
}

// TestSSHAsksQueued: an ssh question is never dropped from the screen while
// ssh waits for it: a second one waits its turn, one replaced by another
// window comes back, and those of a closed pane are refused.
func TestSSHAsksQueued(t *testing.T) {
	m := &model{}
	c1 := &connecting{label: "web1", asked: map[string]bool{}}
	m.conn, m.ov = c1, c1
	m.askSSH(c1, &app.Prompt{Text: "password:", Kind: app.PromptSecret})
	first, ok := m.ov.(*prompt)
	if !ok {
		t.Fatalf("overlay %T, want *prompt", m.ov)
	}

	c2 := &connecting{label: "web2", asked: map[string]bool{}}
	tb := &tab{name: "web2", root: &node{p: &pane{c: c2}}, num: m.nextTabNum("")}
	m.insertTab(tb)
	m.askSSH(c2, &app.Prompt{Text: "Enter PIN:", Kind: app.PromptSecret})
	if m.ov != first {
		t.Fatal("a second question replaced the first")
	}

	m.ov = c1 // e.g. the next login of a batch took the screen
	m.showAsk()
	if m.ov != first {
		t.Fatalf("question not shown again: %T", m.ov)
	}

	first.submit(m, "pw")
	if p, ok := m.ov.(*prompt); !ok || p.label != "Enter PIN" {
		t.Fatalf("second question not shown after the first: %T", m.ov)
	}

	tb.root = nil
	m.dropTab(tb)
	m.ov = nil
	m.showAsk()
	if len(m.asks) != 0 || m.ov != nil {
		t.Fatalf("question of a closed pane kept: %d %T", len(m.asks), m.ov)
	}
}

// TestTabGoneUnderOverlay: the rename prompt and the tab menu of a tab that
// closed while they were open neither panic nor pick another tab.
func TestTabGoneUnderOverlay(t *testing.T) {
	m := &model{}
	newTab := func() *tab {
		tb := &tab{name: "t", root: &node{p: &pane{}}, num: m.nextTabNum("")}
		m.insertTab(tb)
		return tb
	}
	t1, t2 := newTab(), newTab()

	m.renameTab(t1)
	p, ok := m.ov.(*prompt)
	if !ok {
		t.Fatalf("overlay %T, want *prompt", m.ov)
	}
	menu := m.tabMenu().(*menu)
	t1.root = nil // its last pane closed
	m.dropTab(t1)
	p.submit(m, "")
	if t1.name != "t" {
		t.Fatalf("closed tab renamed to %q", t1.name)
	}

	m.switchTab(0)
	menu.items[1].run(m) // the closed t1
	if m.active != 0 {
		t.Fatalf("menu item of a closed tab switched to %d", m.active)
	}
	menu.items[2].run(m) // t2, now at position 1
	if m.active != 1 || m.tabs[0] != t2 {
		t.Fatalf("menu item of t2 switched to %d", m.active)
	}
}

// TestTabNumbersStable covers closing a tab, selecting by number, a new
// tab taking the freed number, the bar order, and active/last upkeep.
func TestTabNumbersStable(t *testing.T) {
	m := &model{}
	newTab := func() *tab {
		tb := &tab{name: "t", root: &node{p: &pane{}}, num: m.nextTabNum("")}
		m.insertTab(tb)
		return tb
	}
	t1, t2, t3 := newTab(), newTab(), newTab()
	if t1.num != 1 || t2.num != 2 || t3.num != 3 {
		t.Fatalf("nums: %d %d %d", t1.num, t2.num, t3.num)
	}
	m.switchTab(2) // active: t2
	m.switchTab(3) // last: t2, active: t3

	// close tab 1 of three: the others keep their numbers
	m.dropTab(t1)
	if len(m.tabs) != 2 || m.tabs[0] != t2 || m.tabs[1] != t3 {
		t.Fatalf("tabs after drop: %v", m.tabs)
	}
	if t2.num != 2 || t3.num != 3 {
		t.Fatalf("nums changed after drop: %d %d", t2.num, t3.num)
	}
	if m.active != 2 || m.last != 1 { // positions shifted left, t3 is active, t2 is last
		t.Fatalf("active=%d last=%d after drop", m.active, m.last)
	}

	// digits select by number, not position
	if m.prefixCmd(digitKey("2")); m.active != 1 { // t2 is at position 1
		t.Fatalf("digit 2 selected position %d", m.active)
	}
	if m.prefixCmd(digitKey(";")); m.active != 2 { // back to t3
		t.Fatalf("prefix ; selected position %d", m.active)
	}
	for _, want := range []int{1, 2} { // tab toggles between the two last tabs
		if m.prefixCmd(tea.KeyMsg{Type: tea.KeyTab}); m.active != want {
			t.Fatalf("prefix tab selected position %d, want %d", m.active, want)
		}
	}
	m.prefixCmd(digitKey("1"))
	if !m.isErr || m.status != "no tab 1" {
		t.Fatalf("status=%q isErr=%v, want \"no tab 1\" error", m.status, m.isErr)
	}

	// a new tab takes the freed number, the bar keeps number order
	t4 := newTab()
	if t4.num != 1 {
		t.Fatalf("new tab num %d, want 1", t4.num)
	}
	if m.tabs[0] != t4 || m.tabs[1] != t2 || m.tabs[2] != t3 {
		t.Fatalf("bar order: %v", m.tabs)
	}
}

// TestCloseShowsNeighbour covers closing the active tab by default: the
// tab on its right comes, at the end the one on its left, the host list
// only when the tenant has no tabs left; tabs of other tenants are not
// taken, and ; still goes back to the tab shown before.
func TestCloseShowsNeighbour(t *testing.T) {
	m := &model{tenant: "dev"}
	newTab := func(tenant string) *tab {
		tb := &tab{name: "t", tenant: tenant, root: &node{p: &pane{}}, num: m.nextTabNum(tenant)}
		m.insertTab(tb)
		return tb
	}
	t1, t2, t3, t4 := newTab("dev"), newTab("dev"), newTab("dev"), newTab("dev")
	newTab("prod")
	m.switchTab(m.tabIndex(t4))
	m.switchTab(m.tabIndex(t2))

	m.dropTab(t2)
	if m.tab() != t3 || m.last != m.tabIndex(t4) {
		t.Fatalf("after closing t2: %v last %d, want t3, last t4", m.tab(), m.last)
	}
	m.dropTab(t3)
	if m.tab() != t4 {
		t.Fatalf("after closing t3: %v, want t4", m.tab())
	}
	m.dropTab(t4)
	if m.tab() != t1 {
		t.Fatalf("after closing t4: %v, want t1", m.tab())
	}
	m.dropTab(t1)
	if m.active != 0 || m.last != 0 {
		t.Fatalf("after closing the last dev tab: active %d last %d", m.active, m.last)
	}
}

// TestCloseShowsPreviousTab covers closing the active tab with
// close_to_last: the tab shown before it comes back, then a neighbour, the
// host list only when the tenant has no tabs left; tabs of other tenants
// are not taken.
func TestCloseShowsPreviousTab(t *testing.T) {
	m := &model{tenant: "dev", toLast: true}
	newTab := func(tenant string) *tab {
		tb := &tab{name: "t", tenant: tenant, root: &node{p: &pane{}}, num: m.nextTabNum(tenant)}
		m.insertTab(tb)
		return tb
	}
	t1, t2, t3, t4 := newTab("dev"), newTab("dev"), newTab("dev"), newTab("dev")
	other := newTab("prod")
	m.switchTab(m.tabIndex(t3))
	m.switchTab(m.tabIndex(t1))
	m.switchTab(m.tabIndex(t4))
	t2.activity = true

	m.dropTab(t4)
	if m.tab() != t1 {
		t.Fatalf("after closing t4: %v, want t1", m.tab())
	}
	if m.last != m.tabIndex(t3) {
		t.Fatalf("after closing t4: last %d, want t3", m.last)
	}
	m.dropTab(t1)
	if m.tab() != t3 {
		t.Fatalf("after closing t1: %v, want t3", m.tab())
	}
	m.dropTab(t3)
	if m.tab() != t2 || t2.activity {
		t.Fatalf("after closing t3: %v activity %v, want t2 seen", m.tab(), t2.activity)
	}
	m.dropTab(t2)
	if m.active != 0 || m.last != 0 {
		t.Fatalf("after closing the last dev tab: active %d last %d", m.active, m.last)
	}
	if len(m.tabs) != 1 || m.tabs[0] != other {
		t.Fatalf("tabs left: %v", m.tabs)
	}
}

func mkPane(host string, authed bool, code int) *pane {
	s := &app.Session{Host: host}
	s.Result = app.Result{Authed: authed, Code: code}
	return &pane{s: s, scr: newScreen(20, 5)}
}

// TestTabBarMarks covers the zoom and ✓/✗ marks of a tab label.
func TestTabBarMarks(t *testing.T) {
	m := &model{w: 120}
	p1, p2 := mkPane("db1", false, 0), mkPane("db2", false, 0)
	defer p1.scr.close()
	defer p2.scr.close()
	tb := &tab{name: "db1", num: 1, root: &node{p: p1}}
	m.tabs = []*tab{tb}

	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 db1 ") || strings.Contains(bar, "(") {
		t.Fatalf("single pane: %q", bar)
	}

	tb.root = &node{wide: true, a: &node{p: p1}, b: &node{p: p2}}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 db1 ") || strings.Contains(bar, "(") {
		t.Fatalf("two panes: %q", bar)
	}

	tb.zoom = true
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 db1 Z ") {
		t.Fatalf("zoom mark: %q", bar)
	}

	p1.done, p2.done = true, true
	p1.s.Result.Authed, p2.s.Result.Authed = true, true
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " ✓ ") {
		t.Fatalf("clean exit: %q", bar)
	}
	p2.s.Result.Code = 1
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " ✗ ") || strings.Contains(bar, "✓") {
		t.Fatalf("failed exit: %q", bar)
	}
}

func TestPassthroughBar(t *testing.T) {
	p1, p2 := mkPane("web1", false, 0), mkPane("web2", false, 0)
	defer p1.scr.close()
	defer p2.scr.close()
	p1.passthrough = true
	tb := &tab{name: "web1", num: 1, root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	m := &model{w: 120, tabs: []*tab{tb}, active: 1}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⇣web1 ") || !strings.Contains(bar, "keys → web1 · F12 back") {
		t.Fatalf("active: %q", bar)
	}
	m.active = 0
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "⇣web1 ") || strings.Contains(bar, "F12 back") {
		t.Fatalf("inactive tab: %q", bar)
	}
	m.active, tb.focus = 1, p2
	if bar := ansi.Strip(m.tabBar()); strings.Contains(bar, "⇣") || strings.Contains(bar, "F12 back") {
		t.Fatalf("other pane: %q", bar)
	}
	tb.focus, p1.done = p1, true
	if bar := ansi.Strip(m.tabBar()); strings.Contains(bar, "⇣") || strings.Contains(bar, "F12 back") {
		t.Fatalf("exited pane: %q", bar)
	}
}

// TestSxTab covers the host list tab: always first, labelled with the
// tenant, reached with the prefix and m or 0.
func TestSxTab(t *testing.T) {
	m := &model{w: 120, tenant: "lab"}
	p := mkPane("db1", false, 0)
	defer p.scr.close()
	m.tabs = []*tab{{name: "db1", tenant: "lab", num: 1, root: &node{p: p}, focus: p}}
	for _, k := range []string{"m", "0"} {
		m.switchTab(1)
		if bar := ansi.Strip(m.tabBar()); !strings.HasPrefix(bar, " lab │ 1 db1 ") {
			t.Fatalf("bar %q", bar)
		}
		m.prefixCmd(digitKey(k))
		if m.active != 0 {
			t.Fatalf("prefix %s: active %d", k, m.active)
		}
	}
}

func TestTabBarFollowsActiveTab(t *testing.T) {
	m := &model{w: 40, tenant: "lab"}
	m.tabs = append(m.tabs, &tab{tenant: "other", num: 1})
	for i := 1; i <= 11; i++ {
		m.tabs = append(m.tabs, &tab{tenant: "lab", num: i, name: "local", root: &node{p: &pane{}}})
	}
	m.tabs[10].name = "東京"
	m.switchTab(12)
	check := func(label string, want int) {
		t.Helper()
		bar := ansi.Strip(m.tabBar())
		i := strings.Index(bar, label)
		if i < 0 || ansi.StringWidth(bar) != m.w {
			t.Fatalf("want %q in %d columns, got %q", label, m.w, bar)
		}
		x := ansi.StringWidth(bar[:i])
		for col := x; col < x+ansi.StringWidth(label); col++ {
			if got := m.tabAt(col); got != want {
				t.Fatalf("tabAt(%d) = %d, want %d in %q", col, got, want, bar)
			}
		}
	}
	check(" lab ", 0)
	check("…", -1)
	check("10 東京", 11)
	check("11 local", 12)
	m.setStatus(strings.Repeat("a", 60), false)
	check("11 local", 12)
	if bar := ansi.Strip(m.tabBar()); !strings.HasPrefix(bar, " … 11 local ") || m.tabAt(1) != -1 {
		t.Fatalf("short tenant with status: %q", bar)
	}
	m.Update(statusExpireMsg{m.statusGen})
	m.w = 24
	m.tabs[11].name = strings.Repeat("東京", 12)
	check("11 東京", 12)
	if bar := ansi.Strip(m.tabBar()); strings.Count(bar, "…") != 2 || m.tabAt(0) != -1 || m.tabAt(19) != -1 {
		t.Fatalf("long active tab: %q", bar)
	}
	m.switchTab(2)
	check("1 local", 2)
	m.w = 18
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 local …") {
		t.Fatalf("right edge: %q", bar)
	}
	m.w = 180
	check("11 東京", 12)
}

// TestClearStaleSync covers dropping a leftover multi-input mark once a
// tab is down to a single pane.
func TestClearStaleSync(t *testing.T) {
	p1, p2 := &pane{sync: true}, &pane{sync: true}
	tb := &tab{root: &node{p: p1}}
	tb.split(p1, p2, true)
	tb.remove(p2)
	tb.clearStaleSync()
	if p1.sync {
		t.Fatal("stale multi-input mark not cleared with a single pane left")
	}

	p3, p4 := &pane{sync: true}, &pane{sync: true}
	tb2 := &tab{root: &node{p: p3}}
	tb2.split(p3, p4, true)
	tb2.clearStaleSync()
	if !p3.sync || !p4.sync {
		t.Fatal("marks wrongly cleared with two panes")
	}
}

// TestNoteBar covers a fresh status at the right end of the tab bar in
// place of the load, the tabs staying clickable, and the bar after it.
func TestNoteBar(t *testing.T) {
	p := &pane{}
	m := &model{w: 60, tenant: "lab", uptime: "5h", tabs: []*tab{{num: 1, name: "web1", tenant: "lab"}, {num: 2, name: "db1", tenant: "lab", root: &node{p: p}}}, active: 2}
	m.setStatus("multi-input: 2 panes", false)
	bar := ansi.Strip(m.tabBar())
	if !strings.HasPrefix(bar, " lab │ 1 web1 ✓ │ 2 db1 ") || !strings.HasSuffix(bar, " ⌨ multi-input: 2 panes ") || len([]rune(bar)) != 60 {
		t.Fatalf("note bar %q", bar)
	}
	for x, want := range map[int]int{1: 0, 6: 1, 17: 2, 30: -1} {
		if got := m.tabAt(x); got != want {
			t.Fatalf("tabAt(%d) = %d, want %d", x, got, want)
		}
	}
	m.Update(statusExpireMsg{m.statusGen})
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "1 web1") || strings.Contains(bar, "multi-input") || !strings.Contains(bar, "↑ 5h") {
		t.Fatalf("bar after the note %q", bar)
	}

	// in the host list a message goes there too, an error to the status line
	m.active = 0
	m.setStatus("db1 closed", false)
	if bar := ansi.Strip(m.tabBar()); !strings.HasSuffix(bar, " db1 closed ") || m.statusLine() != "" {
		t.Fatalf("list note %q, status line %q", bar, m.statusLine())
	}
	m.setStatus("db1: exit 255", true)
	if bar := ansi.Strip(m.tabBar()); strings.Contains(bar, "exit") || m.statusLine() == "" {
		t.Fatalf("list error in the bar %q", bar)
	}
}

// TestStatusExpires covers an informational status going away after a
// while, as a slip does, unlike a newer one, an error and the pick hint.
func TestStatusExpires(t *testing.T) {
	m := &model{}
	set := func(s string, isErr bool) tea.Cmd {
		_, cmd := m.Update(applyMsg(func(m *model) tea.Cmd { m.setStatus(s, isErr); return nil }))
		return cmd
	}
	if set("saved as web1", false) == nil {
		t.Fatal("no expiry scheduled")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyDown}); cmd != nil {
		t.Fatal("expiry scheduled twice")
	}
	old := m.statusGen
	set("web1 closed", false)
	m.Update(statusExpireMsg{old})
	if m.status != "web1 closed" {
		t.Fatalf("an older expiry cleared a newer status: %q", m.status)
	}
	m.Update(statusExpireMsg{m.statusGen})
	if m.status != "" {
		t.Fatalf("status %q did not expire", m.status)
	}
	m.tabs, m.active = []*tab{{}}, 1
	if set("no tab 1", true) == nil {
		t.Fatal("no expiry of the line under the tab bar scheduled")
	}
	if !m.noteShown() {
		t.Fatal("error not under the tab bar")
	}
	m.Update(statusExpireMsg{m.statusGen})
	if m.status != "no tab 1" || m.noteShown() || !strings.Contains(m.barRight(), "no tab 1") {
		t.Fatalf("error cleared or not moved to the tab bar: %q", m.status)
	}
	m.Update(applyMsg(func(m *model) tea.Cmd { m.setSlip("no key ^B q"); return nil }))
	m.Update(statusExpireMsg{m.statusGen})
	if m.status != "" {
		t.Fatalf("slip %q did not expire", m.status)
	}
	m.tabs, m.active = nil, 0
	m.picking = &batch{}
	defer func() { m.picking = nil }()
	set("choose the host for the new pane", false)
	m.Update(statusExpireMsg{m.statusGen})
	if m.status == "" {
		t.Fatal("the pick hint expired")
	}
}

// TestBarLoad: the load and the uptime of the focused pane's host (of this
// machine in the host list) at the right end of the tab bar after the prefix icon, lit while the prefix is armed;
// narrower, the load gives way.
func TestBarLoad(t *testing.T) {
	p := &pane{scr: newScreen(20, 5)}
	defer p.scr.close()
	m := &model{w: 160, stats: true, uptime: "3d"}
	m.tabs, m.active = []*tab{{name: "web", root: &node{p: p}, focus: p}}, 1
	m.Update(uptimeMsg{"5h"})
	m.Update(statsMsg{p: p, smp: sysstat.Sample{CPUBusy: 10, CPUTotal: 100, MemTotal: 100, MemAvail: 60, DiskUsed: 3, DiskAvail: 1}})
	m.Update(statsMsg{p: p, smp: sysstat.Sample{CPUBusy: 60, CPUTotal: 200, MemTotal: 100, MemAvail: 60, DiskUsed: 3, DiskAvail: 1, Uptime: 50 * time.Hour}})
	idle := m.barRight()
	if r := ansi.Strip(idle); r != " ⌨  cpu 50% mem 40% disk 75% ↑ 2d " {
		t.Fatalf("wide bar: %q", r)
	}
	m.w = 30
	if r := ansi.Strip(m.barRight()); r != " ⌨  ↑ 2d " {
		t.Fatalf("very narrow bar: %q", r)
	}
	m.w, m.prefix = 160, true
	if armed := m.barRight(); ansi.Strip(armed) != ansi.Strip(idle) {
		t.Fatalf("armed prefix: %q, idle %q", armed, idle)
	}
	m.prefix = false
	m.prefixCmd(digitKey("i"))
	if r := ansi.Strip(m.barRight()); r != " ⌨ load: off " {
		t.Fatalf("note in place of the load: %q", r)
	}
	m.Update(statusExpireMsg{m.statusGen})
	if r := ansi.Strip(m.barRight()); strings.Contains(r, "cpu") || !strings.Contains(r, "↑ 2d") {
		t.Fatalf("load shown after prefix i: %q", r)
	}
	m.active = 0
	if r := ansi.Strip(m.barRight()); !strings.Contains(r, "↑ 5h") {
		t.Fatalf("uptime in the host list: %q", r)
	}
}

// TestTabsPerTenant: a tab belongs to the tenant it was opened in: the tab
// bar, tab keys and numbers see the current tenant's tabs only, entering a
// tenant leaves a tab of another one, and showing such a tab enters its
// tenant.
func TestTabsPerTenant(t *testing.T) {
	setup(t, "lab", "prod", "dev")
	m := New(Options{Tenant: "lab"}).(*model)
	m.w, m.h = 120, 20
	mk := func(name, tenant string) *tab {
		p := mkPane(name, true, 0)
		t.Cleanup(p.scr.close)
		tb := &tab{name: name, tenant: tenant, root: &node{p: p}, focus: p, num: m.nextTabNum(tenant)}
		p.t = tb
		m.insertTab(tb)
		return tb
	}
	web, api, db := mk("web", "lab"), mk("api", "prod"), mk("db", "lab")
	if web.num != 1 || db.num != 2 || api.num != 1 {
		t.Fatalf("numbers web %d db %d api %d", web.num, db.num, api.num)
	}
	m.switchTab(m.tabIndex(db))
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 web ") || !strings.Contains(bar, " 2 db ") || strings.Contains(bar, "api") {
		t.Fatalf("lab bar %q", bar)
	}
	steps := []struct {
		key  string
		want *tab
	}{{"n", nil}, {"n", web}, {"n", db}, {"p", web}, {"p", nil}, {"p", db}, {"1", web}}
	for _, s := range steps {
		if m.prefixCmd(digitKey(s.key)); m.tab() != s.want || m.tenant != "lab" {
			t.Fatalf("prefix %s: tab %v tenant %s", s.key, m.tab(), m.tenant)
		}
	}
	u := m.tabMenu().(*menu)
	var items []string
	for _, it := range u.items {
		items = append(items, it.label)
	}
	want := []string{"  dev · host list", "● lab · host list", "  ├ 1 web", "  └ 2 db", "  prod · host list", "  └ 1 api"}
	if !slices.Equal(items, want) || u.cur != 2 {
		t.Fatalf("tab menu %q cur %d, want %q cur 2", items, u.cur, want)
	}
	u.items[5].run(m)
	if m.tenant != "prod" || m.tab() != api {
		t.Fatalf("menu api: tenant %s tab %v", m.tenant, m.tab())
	}
	u2 := m.tabMenu().(*menu)
	if u2.items[1].label != "  lab · host list" || u2.items[4].label != "● prod · host list" || u2.cur != 5 {
		t.Fatalf("tab menu in prod %q %q cur %d", u2.items[1].label, u2.items[4].label, u2.cur)
	}
	u2.items[2].run(m)
	if m.tenant != "lab" || m.tab() != web {
		t.Fatalf("menu web: tenant %s tab %v", m.tenant, m.tab())
	}
	u.items[0].run(m)
	if m.tenant != "dev" || m.active != 0 {
		t.Fatalf("menu dev host list: tenant %s active %d", m.tenant, m.active)
	}
	m.enterTenant("lab")
	if u := m.tabMenu().(*menu); m.active != 0 || u.cur != 1 {
		t.Fatalf("tab menu from lab's host list: active %d cur %d", m.active, u.cur)
	}
	m.switchTab(m.tabIndex(web))

	m.enterTenant("prod")
	if m.active != 0 || m.last != 0 {
		t.Fatalf("entering prod: active %d last %d", m.active, m.last)
	}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, " 1 api ") || strings.Contains(bar, "web") {
		t.Fatalf("prod bar %q", bar)
	}
	if m.prefixCmd(digitKey("2")); m.tab() != nil || !strings.Contains(m.status, "no tab 2") {
		t.Fatalf("prefix 2 in prod: tab %v status %q", m.tab(), m.status)
	}
	m.switchTab(m.tabIndex(web)) // as a new pane does in a tab of lab
	if m.tenant != "lab" || m.tab() != web {
		t.Fatalf("showing web: tenant %s tab %v", m.tenant, m.tab())
	}

	var labels []string
	for _, it := range m.tenantMenu().(*menu).items {
		labels = append(labels, it.label)
	}
	if got := strings.Join(labels, ","); !strings.Contains(got, "● lab (2 tabs),  prod (1 tab),") {
		t.Fatalf("tenant menu %q", got)
	}
	for _, it := range m.tenantMenu().(*menu).items {
		if strings.HasPrefix(it.label, "delete tenant") {
			it.run(m)
		}
	}
	if _, ok := m.ov.(*confirm); ok || !strings.Contains(m.status, "tenant lab has 2 open tabs") || !app.TenantExists("lab") {
		t.Fatalf("delete with open tabs: overlay %T status %q", m.ov, m.status)
	}

	m.switchTab(m.tabIndex(db))
	m.switchTab(m.tabIndex(web))
	m.dropTab(db) // the tab before db is prod's api
	if m.prefixCmd(digitKey(";")); m.tenant != "lab" || m.tab() != nil {
		t.Fatalf("prefix ; after closing the last tab: tenant %s tab %v", m.tenant, m.tab())
	}

	m.dropTab(api)
	m.enterTenant("prod")
	if m.hasTabs() || strings.Contains(m.view(), "web") {
		t.Fatal("prod without tabs shows a tab bar")
	}

	s, err := app.Prepare(app.Request{Tenant: "prod", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	web.root = &node{wide: true, a: &node{p: web.focus}, b: &node{p: &pane{s: s, t: web}}}
	for _, it := range m.tenantMenu().(*menu).items {
		if strings.HasPrefix(it.label, "delete tenant") {
			it.run(m)
		}
	}
	if _, ok := m.ov.(*confirm); ok || !strings.Contains(m.status, "tenant prod has an open tab") {
		t.Fatalf("delete with a pane in a tab of lab: overlay %T status %q", m.ov, m.status)
	}
}

// TestLastTabAcrossTenants: prefix ; goes back and forth between the last two
// tabs also when they belong to different tenants.
func TestLastTabAcrossTenants(t *testing.T) {
	setup(t, "global", "app1")
	m := New(Options{Tenant: "global"}).(*model)
	mk := func(name, tenant string) *tab {
		p := mkPane(name, true, 0)
		t.Cleanup(p.scr.close)
		tb := &tab{name: name, tenant: tenant, root: &node{p: p}, focus: p, num: m.nextTabNum(tenant)}
		p.t = tb
		m.insertTab(tb)
		return tb
	}
	agent, web := mk("agent", "global"), mk("web", "app1")
	m.switchTab(m.tabIndex(agent))
	m.switchTab(m.tabIndex(web))
	steps := []struct {
		tenant string
		want   *tab
	}{{"global", agent}, {"app1", web}, {"global", agent}}
	for i, s := range steps {
		if m.prefixCmd(digitKey(";")); m.tenant != s.tenant || m.tab() != s.want {
			t.Fatalf("prefix ; #%d: tenant %s tab %v, want %s %v", i+1, m.tenant, m.tab(), s.tenant, s.want)
		}
	}
}

func TestBackgroundExitKeepsHostSelection(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"web1", "web2"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: "web1"})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if err := history.Append("lab", history.Record{Host: "web1"}); err != nil {
		t.Fatal(err)
	}
	s.Result = app.Result{Authed: true, Host: "web1"}
	m.connDone(s)
	if r := m.target(); r == nil || r.Target != "web2" || m.shown[0].LastUsed.IsZero() {
		t.Fatalf("target %+v after refresh: %+v", r, m.shown)
	}
}

// TestBackgroundSessionEnds: a session ending in a tab of another tenant
// leaves the current tenant and its shown tab alone.
func TestBackgroundSessionEnds(t *testing.T) {
	setup(t, "lab", "prod")
	m := New(Options{Tenant: "lab"}).(*model)
	s, err := app.Prepare(app.Request{Tenant: "prod", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	s.Result = app.Result{Authed: true}
	p := &pane{s: s, scr: newScreen(20, 5), done: true, gone: make(chan struct{})}
	api := &tab{name: "sh", tenant: "prod", num: 1, root: &node{p: p}, focus: p}
	p.t = api
	q := mkPane("web", true, 0)
	defer q.scr.close()
	web := &tab{name: "web", tenant: "lab", num: 1, root: &node{p: q}, focus: q}
	q.t = web
	m.insertTab(api)
	m.insertTab(web)
	m.switchTab(m.tabIndex(web))
	m.closePane(p)
	if m.tenant != "lab" || m.tab() != web || len(m.tabs) != 1 {
		t.Fatalf("tenant %s tab %v tabs %d", m.tenant, m.tab(), len(m.tabs))
	}
}

// TestNoLoadWhileAway: a detached sx reads no load; attaching reads it at
// once.
func TestNoLoadWhileAway(t *testing.T) {
	m := &model{w: 120, stats: true}
	p := mkPane("web1", true, 0)
	defer p.scr.close()
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m.tabs, m.active = []*tab{tb}, 1

	m.Update(awayMsg(true))
	m.Update(statsTickMsg{m.statsGen})
	if p.st.busy {
		t.Fatal("the load was read while detached")
	}
	if _, cmd := m.Update(awayMsg(false)); cmd == nil || !p.st.busy {
		t.Fatal("the load was not read on attach")
	}
}

// TestDropTabReleasesTab: a closed tab holds a whole ssh session and its
// terminal emulator, so no tab may stay reachable through the spare capacity
// of m.tabs after it is dropped.
func TestDropTabReleasesTab(t *testing.T) {
	m := &model{tenant: "dev"}
	var ts []*tab
	for range 3 {
		tb := &tab{name: "t", tenant: "dev", root: &node{p: &pane{}}, num: m.nextTabNum("dev")}
		m.insertTab(tb)
		ts = append(ts, tb)
	}
	m.switchTab(m.tabIndex(ts[2]))
	for len(m.tabs) > 0 {
		m.dropTab(m.tabs[len(m.tabs)-1])
	}
	for i, x := range m.tabs[:cap(m.tabs)] {
		if x != nil {
			t.Fatalf("m.tabs[%d] past len still holds tab %q", i, x.name)
		}
	}
}
