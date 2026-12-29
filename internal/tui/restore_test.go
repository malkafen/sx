package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/resurrect"
)

func newStore(t *testing.T) *resurrect.Store {
	t.Helper()
	st := resurrect.NewStore(config.RestoreSettings())
	release, err := st.Lock()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return st
}

func prepared(t *testing.T, r app.Request) *pane {
	t.Helper()
	s, err := app.Prepare(r)
	if err != nil {
		t.Fatal(err)
	}
	return &pane{s: s, scr: newScreen(20, 5), gone: make(chan struct{})}
}

// twoTabs is tab 1 "web" (web1 | web2 running a command above a local
// shell, focus on the shell zoomed, the right two in multi-input) and tab 3
// "db" with passthrough, shown.
func twoTabs(t *testing.T) *model {
	t.Helper()
	for _, n := range []string{"web1", "web2", "db1"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: n + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	p1 := prepared(t, app.Request{Tenant: "lab", Target: "web1", Groups: []string{"prod"}})
	p2 := prepared(t, app.Request{Tenant: "lab", Target: "web2", Args: []string{"-p", "2222", "--", "uptime"}})
	p3 := prepared(t, app.Request{Tenant: "lab", Local: true})
	p4 := prepared(t, app.Request{Tenant: "lab", Target: "db1"})
	p2.sync, p3.sync, p4.passthrough = true, true, true
	m := &model{tenant: "lab", w: 100, h: 30}
	web := &tab{name: "web", tenant: "lab", num: 1, root: &node{p: p1}, focus: p3}
	p1.t = web
	web.split(p1, p2, true)
	web.split(p2, p3, false)
	web.root.ratio, web.root.b.ratio = 0.3, 0.6
	web.zoom = true
	db := &tab{name: "db", tenant: "lab", num: 3, root: &node{p: p4}, focus: p4}
	p4.t = db
	m.insertTab(web)
	m.insertTab(db)
	m.active = 2
	return m
}

func shape(n *node) string {
	if n.p != nil {
		return n.p.label()
	}
	return "(" + shape(n.a) + map[bool]string{true: "|", false: "/"}[n.wide] + shape(n.b) + ")"
}

func TestSnapshot(t *testing.T) {
	setup(t, "lab")
	snap := twoTabs(t).snapshot()
	if snap.Active != 3 || len(snap.Tabs) != 2 {
		t.Fatalf("active %d, %d tabs", snap.Active, len(snap.Tabs))
	}
	web, db := snap.Tabs[0], snap.Tabs[1]
	if web.Num != 1 || web.Name != "web" || db.Num != 3 || db.Name != "db" || !web.Zoom || db.Zoom {
		t.Fatalf("tabs %+v %+v", web, db)
	}
	r := web.Root
	if !r.Wide || r.Ratio != 0.3 || r.B.Wide || r.B.Ratio != 0.6 || r.A.Pane == nil || r.B.A.Pane == nil || r.B.B.Pane == nil {
		t.Fatalf("tree %+v", r)
	}
	p1, p2, p3, p4 := r.A.Pane, r.B.A.Pane, r.B.B.Pane, db.Root.Pane
	if p1.Target != "web1" || p1.Tenant != "lab" || !p1.Saved || p1.Focus || p1.Sync || p1.Command {
		t.Fatalf("web1 %+v", p1)
	}
	if p2.Target != "web2" || strings.Join(p2.Args, " ") != "-p 2222 -- uptime" || !p2.Command || !p2.Sync || p2.Focus {
		t.Fatalf("web2 %+v", p2)
	}
	if !p3.Local || p3.Saved || !p3.Focus || !p3.Sync || p3.Command {
		t.Fatalf("local %+v", p3)
	}
	if p4.Command || !p4.Passthrough || !p4.Focus || p4.Text != nil {
		t.Fatalf("db1 %+v", p4)
	}
	if err := (&resurrect.Snapshot{Version: resurrect.Version, Tabs: snap.Tabs}).Valid(); err != nil {
		t.Fatal(err)
	}
}

// TestRestoreSnapshot: a fresh model rebuilds the saved tabs with restored
// panes and queues the reconnects, the shown tab first, without the pane
// that ran a command; restored panes are not live sessions.
func TestRestoreSnapshot(t *testing.T) {
	setup(t, "lab")
	orig := twoTabs(t)
	st := newStore(t)
	if _, err := st.Save(orig.snapshot()); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	if len(m.tabs) != 2 || m.tabs[0].num != 1 || m.tabs[0].name != "web" || m.tabs[1].num != 3 || m.tabs[1].name != "db" {
		t.Fatalf("tabs %+v", m.tabs)
	}
	if m.active != 2 || m.status != "restored 2 tabs" {
		t.Fatalf("active %d status %q", m.active, m.status)
	}
	web := m.tabs[0]
	if got := shape(web.root); got != "(web1|(web2/local))" || web.root.ratio != 0.3 || web.root.b.ratio != 0.6 {
		t.Fatalf("tree %s %v %v", got, web.root.ratio, web.root.b.ratio)
	}
	if !web.zoom || m.tabs[1].zoom {
		t.Fatal("zoom")
	}
	if web.root.parent != nil || web.root.a.parent != web.root || web.root.b.b.parent != web.root.b {
		t.Fatal("parent links")
	}
	ps := append(web.root.panes(), m.tabs[1].root.panes()...)
	for _, p := range ps {
		if !p.done || !p.s.Restored() || p.t == nil || p.t.root.find(p) == nil {
			t.Fatalf("%s: done %v restored %v", p.label(), p.done, p.s.Restored())
		}
	}
	if web.focus != ps[2] || m.tabs[1].focus != ps[3] || !ps[1].sync || !ps[2].sync || ps[0].sync || !ps[3].passthrough {
		t.Fatal("focus or flags")
	}
	var order []string
	for _, p := range m.redo.queue {
		order = append(order, p.label())
	}
	if strings.Join(order, " ") != "db1 web1 local" {
		t.Fatalf("reconnect order %v", order)
	}
	if n := m.liveSessions(); n != 0 || len(m.openHostNames()) != 0 {
		t.Fatalf("live %d open %v", n, m.openHostNames())
	}
	if last := ansi.Strip(m.renderPane(web, ps[0], 60, 3)[2]); !strings.Contains(last, "web1: not connected · r reconnect · enter close") {
		t.Fatalf("hint %q", last)
	}
	want, _ := json.Marshal(orig.snapshot())
	if got, _ := json.Marshal(m.snapshot()); string(got) != string(want) {
		t.Fatalf("snapshot of the restored model\n%s\nwant\n%s", got, want)
	}
	m.shutdown() // placeholders: nothing to wait for
	m.closePane(ps[0])
	if m.status != "web1 closed" || m.isErr {
		t.Fatalf("closing a restored pane: %q", m.status)
	}
}

// newStoreAt is another store on the same files, as the next sx start.
func newStoreAt(st *resurrect.Store) *resurrect.Store {
	return &resurrect.Store{Dir: st.Dir, KeyFile: st.KeyFile}
}

// TestRestoreReconnects: the restored panes log in again in their places,
// the command pane stays restored, then the start target and the open
// requests that came meanwhile open in order; an ambiguous one is skipped.
func TestRestoreReconnects(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"a.shell", "b.shell", "c.shell", "d.shell", "e.shell"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: n}); err != nil {
			t.Fatal(err)
		}
	}
	pane := func(target string, args ...string) *resurrect.Node {
		return &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: target, Args: args, Command: len(args) > 0}}
	}
	st := newStore(t)
	if _, err := st.Save(&resurrect.Snapshot{Active: 2, Tabs: []resurrect.Tab{
		{Num: 2, Name: "work", Root: &resurrect.Node{Wide: true, Ratio: 0.5, A: pane("a.shell"), B: pane("b.shell")}},
		{Num: 4, Name: "cmds", Root: pane("u@cmd.example", "--", "true")},
	}}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Target: "c.shell", Restore: newStoreAt(st)}).(*model)
	for _, target := range []string{"shell", "d.shell", "e.shell"} {
		if m.openRequest(Options{Tenant: "lab", Target: target}) != nil {
			t.Fatalf("%s opened during the restore", target)
		}
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(110, 30))
	t.Cleanup(func() { _ = tm.Quit() })
	// lowest free numbers: c.shell, d.shell, e.shell opened in this order
	waitAll(t, tm, " 1 c.shell ", " 2 work ", " 3 d.shell ", " 4 cmds ", " 5 e.shell ")
	_ = tm.Quit()
	m = tm.FinalModel(t, finalOpt()).(*model)
	defer m.shutdown()
	if len(m.tabs) != 5 || len(m.opens) != 0 || m.filter.Value() != "shell" {
		t.Fatalf("%d tabs, %d waiting, filter %q", len(m.tabs), len(m.opens), m.filter.Value())
	}
	for _, p := range m.tabs[1].root.panes() {
		if p.done || p.s.Restored() {
			t.Fatalf("%s not reconnected", p.label())
		}
	}
	if got := shape(m.tabs[1].root); got != "(a.shell|b.shell)" {
		t.Fatalf("tree %s", got)
	}
	if p := m.tabs[3].root.p; !p.done || !p.s.Restored() {
		t.Fatal("the command pane was run")
	}
	if m.tab() != m.tabs[4] {
		t.Fatalf("shown %v", m.tab())
	}
}

func TestRestoreOpenQueueWaitsForTenantConfirmation(t *testing.T) {
	for _, answer := range []string{"y", "n"} {
		t.Run(answer, func(t *testing.T) {
			setup(t, "lab")
			m := New(Options{Tenant: "lab"}).(*model)
			m.redo = &batch{keep: true}
			m.openRequest(Options{Tenant: "new"})
			m.openRequest(Options{Tenant: "lab", Filter: "web"})
			m.begin()
			if _, ok := m.ov.(*confirm); !ok || len(m.opens) != 1 {
				t.Fatalf("overlay %T, queued %d", m.ov, len(m.opens))
			}
			m.openRequest(Options{Tenant: "lab", Filter: "db"})
			if len(m.opens) != 2 {
				t.Fatalf("queued %d, want 2", len(m.opens))
			}
			m.Update(digitKey(answer))
			if len(m.opens) != 0 || m.ov != nil || m.tenant != "lab" || m.filter.Value() != "db" {
				t.Fatalf("queued %d, overlay %T, tenant %q, filter %q", len(m.opens), m.ov, m.tenant, m.filter.Value())
			}
			if app.TenantExists("new") != (answer == "y") {
				t.Fatalf("tenant creation did not follow %q", answer)
			}
		})
	}
}

func TestRestoreOpenQueueWaitsForOtherWindow(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab", Restore: newStore(t)}).(*model)
	p := prepared(t, app.Request{Tenant: "lab", Local: true})
	defer p.scr.close()
	p.t = &tab{tenant: "lab", num: 1, root: &node{p: p}, focus: p}
	m.insertTab(p.t)
	m.switchTab(1)
	m.sig = m.layoutSig()
	m.redo = &batch{keep: true}
	m.openRequest(Options{Tenant: "lab", Filter: "web"})
	m.ov = &text{ttl: "help"}
	m.begin()
	if len(m.opens) != 1 {
		t.Fatalf("queued %d, want 1", len(m.opens))
	}
	m.Update(digitKey("q"))
	if m.active != 0 || m.saveGen != 1 || m.sig != m.layoutSig() {
		t.Fatal("the queued switch to the host list did not schedule a save")
	}
	if len(m.opens) != 0 || m.ov != nil || m.filter.Value() != "web" {
		t.Fatalf("queued %d, overlay %T, filter %q", len(m.opens), m.ov, m.filter.Value())
	}
}

func TestRestoreOpenQueueAcceptsRequestsDuringConfirmation(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.redo = &batch{keep: true}
	m.openRequest(Options{Tenant: "new"})
	m.begin()
	m.openRequest(Options{Tenant: "lab", Filter: "web"})
	if len(m.opens) != 1 {
		t.Fatalf("queued %d, want 1", len(m.opens))
	}
	m.Update(digitKey("n"))
	if len(m.opens) != 0 || m.filter.Value() != "web" {
		t.Fatalf("queued %d, filter %q", len(m.opens), m.filter.Value())
	}
}

func TestOpenRequestQueuesDuringOverlay(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.ov = &text{ttl: "help"}
	m.openRequest(Options{Filter: "web"})
	if len(m.opens) != 1 || m.filter.Value() != "" || m.status != "" {
		t.Fatalf("queued %d filter %q status %q", len(m.opens), m.filter.Value(), m.status)
	}
	m.Update(digitKey("q"))
	if len(m.opens) != 0 || m.filter.Value() != "web" {
		t.Fatalf("after close queued %d filter %q", len(m.opens), m.filter.Value())
	}
}

func TestOpenRequestQueuesDuringConnect(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	c := &connecting{label: "web", asked: map[string]bool{}}
	m.conn, m.ov = c, c
	m.openRequest(Options{Filter: "db"})
	if len(m.opens) != 1 || m.filter.Value() != "" {
		t.Fatalf("queued %d filter %q", len(m.opens), m.filter.Value())
	}
	m.endConn(c)
	m.Update(applyMsg(func(*model) tea.Cmd { return nil }))
	if len(m.opens) != 0 || m.filter.Value() != "db" {
		t.Fatalf("after connect queued %d filter %q", len(m.opens), m.filter.Value())
	}
}

func TestReconnectDeletedHost(t *testing.T) {
	setup(t, "lab")
	const name = "lost.example.com"
	if err := app.AddHost("lab", config.Host{Name: name, Host: "192.0.2.17"}); err != nil {
		t.Fatal(err)
	}
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: name})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	p := &pane{s: s, done: true}
	if err := app.RemoveHost("lab", name); err != nil {
		t.Fatal(err)
	}
	if cmd := m.reconnect(p); cmd == nil || !p.missing || m.conn != nil || m.batch != nil || m.status != "" {
		t.Fatalf("missing %v, status %q", p.missing, m.status)
	}
	if got := p.statusRow(80); !strings.Contains(got, name+": host not found") {
		t.Fatalf("missing host: %q", got)
	}
	if _, err := app.Prepare(s.Retry()); err == nil {
		t.Fatal("retry accepted the deleted name as an address")
	}
}

// TestRestoreHostGone: a restored pane of a saved host deleted since stays
// with a hint instead of trying its name as an address; an address saved
// as such connects; the final status counts the connected panes.
func TestRestoreHostGone(t *testing.T) {
	setup(t, "lab")
	st := newStore(t)
	if _, err := st.Save(&resurrect.Snapshot{Active: 1, Tabs: []resurrect.Tab{{Num: 1, Name: "two", Root: &resurrect.Node{Wide: true, Ratio: 0.5,
		A: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "gone.shell", Saved: true}},
		B: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "u@new.shell"}},
	}}}}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab", Restore: newStoreAt(st)})
	waitFor(t, tm, "restored 1 tab · 1 of 2 panes connected")
	_ = tm.Quit()
	m := tm.FinalModel(t, finalOpt()).(*model)
	defer m.shutdown()
	ps := m.tabs[0].root.panes()
	if !ps[0].missing || !ps[0].s.Restored() || ps[1].done || ps[1].s.Restored() {
		t.Fatalf("gone: missing %v restored %v; address: done %v", ps[0].missing, ps[0].s.Restored(), ps[1].done)
	}
	if m.status != "restored 1 tab · 1 of 2 panes connected" || !m.isErr {
		t.Fatalf("status %q", m.status)
	}
	m.Update(statusExpireMsg{m.statusGen})
	if m.status != "" {
		t.Fatalf("the restore error stays: %q", m.status)
	}
	if last := ansi.Strip(m.renderPane(m.tabs[0], ps[0], 60, 3)[2]); !strings.Contains(last, "gone.shell: host not found · r reconnect · enter close") {
		t.Fatalf("hint %q", last)
	}
	if m.reconnect(ps[0]) == nil || m.batch != nil || m.status != "" || !strings.Contains(ps[0].statusRow(80), "gone.shell: host not found") {
		t.Fatalf("r: %q", m.status)
	}
	if err := app.AddHost("lab", config.Host{Name: "gone.shell", Host: "gone.shell"}); err != nil {
		t.Fatal(err)
	}
	if m.reconnect(ps[0]) == nil || ps[0].missing {
		t.Fatal("r after the host came back")
	}
}

func TestRestoreEscAtHostKey(t *testing.T) {
	setup(t, "lab")
	st := newStore(t)
	if _, err := st.Save(&resurrect.Snapshot{Active: 1, Tabs: []resurrect.Tab{{Num: 1, Name: "two", Root: &resurrect.Node{Wide: true, Ratio: 0.5,
		A: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "u@ask.example"}},
		B: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "u@a.shell"}},
	}}}}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab", Restore: newStoreAt(st)})
	waitFor(t, tm, "yes / no / fingerprint")
	key(tm, tea.KeyEsc)
	waitFor(t, tm, "restored 1 tab · 0 of 2 panes connected")
	_ = tm.Quit()
	m := tm.FinalModel(t, finalOpt()).(*model)
	defer m.shutdown()
	for _, p := range m.tabs[0].root.panes() {
		if !p.done || !p.s.Restored() {
			t.Fatalf("%s connected", p.label())
		}
	}
}

// TestRestoreTenantAndEsc: a failed reconnect in another tenant leaves the
// host list where it was; esc at the master password stops the rest.
func TestRestoreTenantAndEsc(t *testing.T) {
	setup(t, "lab", "other")
	if err := app.AddHost("lab", config.Host{Name: "pw.shell", Host: "pw.shell", User: "u", Auth: "password"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPassword("lab", "lab master pass", "pw.shell", "secret"); err != nil {
		t.Fatal(err)
	}
	st := newStore(t)
	if _, err := st.Save(&resurrect.Snapshot{Active: 1, Tabs: []resurrect.Tab{{Num: 1, Name: "mix", Root: &resurrect.Node{Wide: true, Ratio: 0.5,
		A: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "other", Target: "u@bad.example"}},
		B: &resurrect.Node{Wide: true, Ratio: 0.5,
			A: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "pw.shell", Saved: true}},
			B: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "lab", Target: "u@a.shell"}},
		},
	}}}}); err != nil {
		t.Fatal(err)
	}
	tm := start(t, Options{Tenant: "lab", Restore: newStoreAt(st)})
	waitFor(t, tm, "master password: ")
	key(tm, tea.KeyEsc)
	waitFor(t, tm, "restored 1 tab · 0 of 3 panes connected")
	_ = tm.Quit()
	m := tm.FinalModel(t, finalOpt()).(*model)
	defer m.shutdown()
	if m.tenant != "lab" {
		t.Fatalf("tenant %q", m.tenant)
	}
	for _, p := range m.tabs[0].root.panes() {
		if !p.done || !p.s.Restored() {
			t.Fatalf("%s connected", p.label())
		}
	}
}

func TestSaveDebounce(t *testing.T) {
	setup(t, "lab")
	if err := os.WriteFile(paths.GlobalConfig(), []byte("restore_interval: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Restore: newStore(t)}).(*model)
	change := func(f func(m *model)) {
		m.Update(applyMsg(func(m *model) tea.Cmd { f(m); return nil }))
	}
	change(func(m *model) {})
	if m.saveGen != 0 {
		t.Fatal("save scheduled without a change")
	}
	p := &pane{s: app.Restored(app.Request{Tenant: "lab", Target: "web1"}, true), scr: newScreen(20, 5), done: true, gone: make(chan struct{})}
	change(func(m *model) {
		tb := &tab{name: "web1", num: 1, root: &node{p: p}, focus: p}
		p.t = tb
		m.insertTab(tb)
	})
	m.Update(paneOutputMsg{p})
	if !p.t.activity {
		t.Fatal("hidden output did not mark the tab")
	}
	change(func(m *model) {})
	if m.saveGen != 1 {
		t.Fatalf("%d saves scheduled for one change", m.saveGen)
	}
	change(func(m *model) { m.tabs[0].name = "api" })
	if m.saveGen != 2 {
		t.Fatalf("rename: %d", m.saveGen)
	}
	if cmd, _ := m.saveUpdate(saveDueMsg{1}); cmd != nil {
		t.Fatal("a superseded save ran")
	}
	cmd, _ := m.saveUpdate(saveDueMsg{2})
	if msg, ok := cmd().(layoutSavedMsg); !ok || !msg.changed || msg.err != nil {
		t.Fatalf("save: %+v", msg)
	}
	snap, err := newStoreAt(m.restore).Load()
	if err != nil || len(snap.Tabs) != 1 || snap.Tabs[0].Name != "api" {
		t.Fatalf("saved %+v %v", snap, err)
	}

	cmd = m.prefixCmd(tea.KeyMsg{Type: tea.KeyCtrlS})
	m.Update(cmd())
	if m.status != "layout unchanged" {
		t.Fatalf("ctrl+s: %q", m.status)
	}
	m.tabs[0].name = "db"
	m.Update(m.prefixCmd(tea.KeyMsg{Type: tea.KeyCtrlS})())
	if m.status != "layout saved" {
		t.Fatalf("ctrl+s after a change: %q", m.status)
	}

	m.Update(layoutSavedMsg{err: errors.New("disk full")})
	if m.status != "layout not saved: disk full" || !m.isErr {
		t.Fatalf("error: %q", m.status)
	}
	m.setStatus("web1 closed", false)
	m.Update(layoutSavedMsg{err: errors.New("disk full")})
	if m.status != "web1 closed" {
		t.Fatal("the same background error reported again")
	}

	m.tabs = nil
	if err := m.saveNow(); err != nil {
		t.Fatal(err)
	}
	if snap, err := newStoreAt(m.restore).Load(); err != nil || len(snap.Tabs) != 0 {
		t.Fatalf("after closing every tab: %+v %v", snap, err)
	}
}

// TestNoRestoreWritesNothing: without Options.Restore nothing is read or
// written.
func TestNoRestoreWritesNothing(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	p := &pane{s: app.Restored(app.Request{Tenant: "lab", Target: "web1"}, true), scr: newScreen(20, 5), done: true, gone: make(chan struct{})}
	m.Update(applyMsg(func(m *model) tea.Cmd {
		tb := &tab{name: "web1", num: 1, root: &node{p: p}, focus: p}
		p.t = tb
		m.insertTab(tb)
		return nil
	}))
	if m.saveGen != 0 || m.save(false) != nil || m.saveNow() != nil {
		t.Fatal("save without a store")
	}
	if m.prefixCmd(tea.KeyMsg{Type: tea.KeyCtrlS}) != nil || m.status != "layout saving is off" {
		t.Fatalf("ctrl+s: %q", m.status)
	}
	for _, f := range []string{paths.ResurrectDir(), paths.SessionKey()} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

func restoreText(t *testing.T, on bool) {
	t.Helper()
	conf := "restore_lines: 3\n"
	if on {
		conf += "restore_text: true\n"
	}
	if err := os.WriteFile(paths.GlobalConfig(), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSnapshotText: with restore_text the saved panes carry their last
// lines, without it none; the layout signature ignores them either way.
func TestSnapshotText(t *testing.T) {
	for _, on := range []bool{false, true} {
		setup(t, "lab")
		restoreText(t, on)
		m := New(Options{Tenant: "lab", Restore: newStore(t)}).(*model)
		p := prepared(t, app.Request{Tenant: "lab", Local: true})
		tb := &tab{name: "sh", num: 1, root: &node{p: p}, focus: p}
		p.t = tb
		m.insertTab(tb)
		_, _ = p.scr.Write([]byte("one\r\n\x1b[32mtwo\x1b[m\r\nthree\r\nfour"))
		sig := m.layoutSig()
		got := m.snapshotText().Tabs[0].Root.Pane
		switch {
		case !on && got.Text != nil:
			t.Fatalf("restore_text off: %q", got.Text)
		case on && (len(got.Text) != 3 || !strings.Contains(got.Text[0], "\x1b[32m") || ansi.Strip(strings.Join(got.Text, " ")) != "two three four"):
			t.Fatalf("restore_text on: %q", got.Text)
		}
		_, _ = p.scr.Write([]byte("\r\nfive"))
		if m.layoutSig() != sig || m.snapshot().Tabs[0].Root.Pane.Text != nil {
			t.Fatal("text in the layout signature")
		}
		m.shutdown()
	}
}

// textSnap saves a tab with one pane at target with saved lines (default
// old-1 and a red old-2), at a fixed time, and returns the marker it shows.
func textSnap(t *testing.T, target string, text ...string) (*resurrect.Store, string) {
	t.Helper()
	at := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	st := newStore(t)
	st.Now = func() time.Time { return at }
	if text == nil {
		text = []string{"old-1", "\x1b[31mold-2\x1b[m"}
	}
	if _, err := st.Save(&resurrect.Snapshot{Active: 1, Tabs: []resurrect.Tab{{Num: 1, Name: "t", Root: &resurrect.Node{
		Pane: &resurrect.Pane{Tenant: "lab", Target: target, Text: text},
	}}}}); err != nil {
		t.Fatal(err)
	}
	return st, "── saved " + at.Local().Format("2006-01-02 15:04") + " ──"
}

// sized gives m a window of w×h, as the first tea.WindowSizeMsg does.
func sized(m *model, w, h int) { m.Update(tea.WindowSizeMsg{Width: w, Height: h}) }

// TestRestoredText: a restored pane shows its saved lines and the marker,
// once, after the window has its size; one not reconnected saves the same
// lines and time again, also after the next start. Without restore_text
// nothing is shown or saved.
func TestRestoredText(t *testing.T) {
	setup(t, "lab")
	restoreText(t, true)
	st, marker := textSnap(t, "u@cmd.example")
	m := New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	p := m.tabs[0].root.p
	if got := p.scr.tail(10); len(got) != 0 {
		t.Fatalf("shown before the window size: %q", got)
	}
	sized(m, 80, 24)
	sized(m, 60, 20) // a later resize does not write it again
	if got := ansi.Strip(strings.Join(p.scr.tail(10), "|")); got != "old-1|old-2|"+marker {
		t.Fatalf("shown %q", got)
	}
	if got := p.scr.tail(10)[1]; !strings.Contains(got, "\x1b[31m") {
		t.Fatalf("style lost: %q", got)
	}
	if !strings.Contains(ansi.Strip(strings.Join(m.renderPane(m.tabs[0], p, 60, 5), "\n")), marker) {
		t.Fatal("marker not drawn")
	}
	p.scr.resize(8, 3) // a narrower pane does not change what is saved
	sp := m.snapshotText().Tabs[0].Root.Pane
	if strings.Join(sp.Text, "|") != "old-1|\x1b[31mold-2\x1b[m" || !sp.TextAt.Equal(time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)) {
		t.Fatalf("saved again %q at %v", sp.Text, sp.TextAt)
	}
	if err := m.saveNow(); err != nil {
		t.Fatal(err)
	}
	m.shutdown()
	m = New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	sized(m, 80, 24)
	if got := ansi.Strip(strings.Join(m.tabs[0].root.p.scr.tail(10), "|")); got != "old-1|old-2|"+marker {
		t.Fatalf("after another restart %q", got)
	}
	m.shutdown()

	restoreText(t, false)
	m = New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	defer m.shutdown()
	sized(m, 80, 24)
	if p := m.tabs[0].root.p; len(p.scr.tail(10)) != 0 || m.snapshotText().Tabs[0].Root.Pane.Text != nil {
		t.Fatalf("restore_text off: %q", p.scr.tail(10))
	}
}

// TestRestoredTextSized: the saved lines are written at the window's size,
// not the default one, so the last one and the marker are on screen, also
// in a small window.
func TestRestoredTextSized(t *testing.T) {
	var text []string
	for i := range 30 {
		text = append(text, fmt.Sprintf("old-%d", i))
	}
	for _, sz := range [][2]int{{80, 24}, {40, 10}} {
		setup(t, "lab")
		restoreText(t, true)
		st, marker := textSnap(t, "u@cmd.example", text...)
		m := New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
		sized(m, sz[0], sz[1])
		w, h := m.sessionSize()
		got := ansi.Strip(strings.Join(m.renderPane(m.tabs[0], m.tabs[0].root.p, w, h), "\n"))
		if !strings.Contains(got, "old-29") || !strings.Contains(got, marker) {
			t.Fatalf("%dx%d: %q", sz[0], sz[1], got)
		}
		m.shutdown()
	}
}

// TestRestoredTextLinesLowered: a pane not reconnected saves its lines as
// they were, also after restore_lines was lowered.
func TestRestoredTextLinesLowered(t *testing.T) {
	setup(t, "lab")
	st, _ := textSnap(t, "u@cmd.example")
	if err := os.WriteFile(paths.GlobalConfig(), []byte("restore_text: true\nrestore_lines: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	defer m.shutdown()
	if got := m.snapshotText().Tabs[0].Root.Pane.Text; strings.Join(got, "|") != "old-1|\x1b[31mold-2\x1b[m" {
		t.Fatalf("saved %q", got)
	}
}

// TestReconnectText: the saved lines and the marker go into the new
// session's screen before its output, which follows below them.
func TestReconnectText(t *testing.T) {
	setup(t, "lab")
	restoreText(t, true)
	st, marker := textSnap(t, "u@new.shell")
	tm := start(t, Options{Tenant: "lab", Restore: newStoreAt(st)})
	waitFor(t, tm, "restored 1 tab · 1 of 1 panes connected")
	_ = tm.Quit()
	m := tm.FinalModel(t, finalOpt()).(*model)
	defer m.shutdown()
	p := m.tabs[0].root.p
	if p.done || p.s.Restored() {
		t.Fatal("not reconnected")
	}
	eventually(t, "prompt", func() bool { return strings.Contains(strings.Join(p.scr.tail(10), "|"), "PROMPT$") })
	if got := ansi.Strip(strings.Join(p.scr.tail(10), "|")); got != "old-1|old-2|"+marker+"|PROMPT$" {
		t.Fatalf("screen %q", got)
	}
	if sp := m.snapshotText().Tabs[0].Root.Pane; !sp.TextAt.IsZero() || ansi.Strip(strings.Join(sp.Text, "|")) != "old-2|"+marker+"|PROMPT$" {
		t.Fatalf("saved %q at %v", sp.Text, sp.TextAt)
	}
}

// TestPrefixCtrlS: a ctrl+s prefix is sent on by the prefix twice, not a
// save, and the help says so.
func TestPrefixCtrlS(t *testing.T) {
	pfx, err := config.ParsePrefix("ctrl+s")
	if err != nil {
		t.Fatal(err)
	}
	m := &model{pfx: pfx}
	if m.prefixCmd(tea.KeyMsg{Type: tea.KeyCtrlS}) != nil || m.status != "" {
		t.Fatalf("status %q", m.status)
	}
	help := strings.Join(helpLines(true, pfx, ""), "\n")
	if strings.Contains(help, "save the tabs") || !strings.Contains(help, "send ctrl+s to the session") {
		t.Fatal(help)
	}
	if !strings.Contains(strings.Join(helpLines(true, defaultPrefix, ""), "\n"), "ctrl+s      save the tabs") {
		t.Fatal("no ctrl+s in the help")
	}
}

// TestRestoreTenants: restored tabs go back to their tenants, also from a
// snapshot without Tab.Tenant (the tenant of the first pane), numbers count
// per tenant, the shown tab is one of the current tenant, and the tabs of a
// tenant that is gone join the current one.
func TestRestoreTenants(t *testing.T) {
	setup(t, "lab", "prod")
	pane := func(tn, target string) *resurrect.Node {
		return &resurrect.Node{Pane: &resurrect.Pane{Tenant: tn, Target: target}}
	}
	st := newStore(t)
	if _, err := st.Save(&resurrect.Snapshot{Active: 1, Tabs: []resurrect.Tab{
		{Num: 1, Name: "api", Root: pane("prod", "api1")},
		{Num: 1, Name: "web", Tenant: "lab", Root: pane("lab", "web1")},
		{Num: 2, Name: "old", Root: &resurrect.Node{Wide: true, Ratio: 0.5, A: pane("gone", "old1"),
			B: &resurrect.Node{Pane: &resurrect.Pane{Tenant: "gone", Target: "db1", Saved: true}}}},
	}}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab", Restore: newStoreAt(st)}).(*model)
	var got []string
	for _, tb := range m.tabs {
		got = append(got, fmt.Sprintf("%s:%s:%d", tb.tenant, tb.name, tb.num))
	}
	if strings.Join(got, " ") != "prod:api:1 lab:web:1 lab:old:2" {
		t.Fatalf("tabs %v", got)
	}
	if tb := m.tab(); tb == nil || tb.name != "web" {
		t.Fatalf("shown tab %v", tb)
	}
	var order []string
	for _, p := range m.redo.queue {
		order = append(order, p.label())
	}
	if strings.Join(order, " ") != "web1 old1 db1 api1" {
		t.Fatalf("reconnect order %v", order)
	}
	old := m.tabs[2].root
	if a, b := old.a.p, old.b.p; a.s.Tenant() != "lab" || b.s.Tenant() != "gone" || !hostGone(b) {
		t.Fatalf("panes of a gone tenant: address in %s, saved host in %s (gone %v)", a.s.Tenant(), b.s.Tenant(), hostGone(b))
	}
	snap := m.snapshot()
	if snap.Active != 1 || snap.ActiveTenant != "lab" {
		t.Fatalf("active %d of %q", snap.Active, snap.ActiveTenant)
	}
	snap.Version = resurrect.Version
	if err := snap.Valid(); err != nil {
		t.Fatal(err)
	}

	// the shown tab was prod's 1; sx starts in lab, whose tab 1 is another
	snap.ActiveTenant = "prod"
	other := &model{tenant: "lab", w: 100, h: 30}
	other.applySnapshot(snap)
	if other.tab() != nil {
		t.Fatalf("shown tab %v, want the host list", other.tab())
	}
}

func TestRestorePreset(t *testing.T) {
	setup(t, "lab")
	if err := app.SavePreset("lab", "vpn", &config.Preset{User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	p := prepared(t, app.Request{Tenant: "lab", Target: "192.0.2.1", Preset: "vpn"})
	m := New(Options{Tenant: "lab"}).(*model)
	got := m.restoredPane(snapPane(p, true), time.Now()).s.Retry()
	if got.Preset != "vpn" {
		t.Fatalf("restored %+v", got)
	}
}

func BenchmarkPaneOutputWithRestore(b *testing.B) {
	for _, n := range []int{1, 10, 100} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m := &model{tenant: "lab", restore: &resurrect.Store{}}
			for i := range n {
				p := &pane{s: app.Restored(app.Request{Tenant: "lab", Target: "web"}, true), scr: &screen{}}
				p.t = &tab{tenant: "lab", num: i + 1, name: "web", root: &node{p: p}, focus: p}
				m.tabs = append(m.tabs, p.t)
			}
			m.sig = m.layoutSig()
			msg := paneOutputMsg{m.tabs[n-1].focus}
			b.ReportAllocs()
			for b.Loop() {
				m.Update(msg)
			}
		})
	}
}
