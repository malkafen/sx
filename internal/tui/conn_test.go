package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestExitedSessionDismissesPrompt(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		args []string
	}{
		{"retained pane", "7", []string{"-v", "--", "true"}},
		{"closed pane", "0", []string{"-v"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab")
			dir := t.TempDir()
			readyFile := filepath.Join(dir, "ready")
			exitFile := filepath.Join(dir, "exit")
			t.Setenv("SX_TEST_READY", readyFile)
			t.Setenv("SX_TEST_EXIT", exitFile)
			t.Setenv("SX_TEST_CODE", tc.code)
			ssh := `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && { echo 'controlpath none'; exit 0; }; done
while [ ! -f "$SX_TEST_READY" ]; do
    [ -f "$SX_TEST_EXIT" ] && exit "$SX_TEST_CODE"
    sleep 0.05
done
"$SSH_ASKPASS" 'Enter PIN:' >/dev/null &
while [ ! -f "$SX_TEST_EXIT" ]; do sleep 0.05; done
exit "$SX_TEST_CODE"
`
			if err := os.WriteFile(app.SSHProg, []byte(ssh), 0o755); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(func() {
				_ = os.WriteFile(exitFile, nil, 0o600)
				m.shutdown()
				for _, p := range m.allPanes() {
					p.scr.close()
				}
			})
			m.connect(app.Request{Tenant: "lab", Target: "user@web.example", Args: tc.args})
			c := m.conn
			if c == nil || c.s == nil {
				t.Fatalf("connection not started: %q", m.status)
			}
			next := func() app.Event {
				t.Helper()
				select {
				case ev := <-c.s.Events():
					return ev
				case <-time.After(10 * time.Second):
					t.Fatal("timed out waiting for session event")
					return app.Event{}
				}
			}
			signal := func(file string) {
				t.Helper()
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ev := next()
			if !ev.Authed {
				t.Fatalf("first event: %+v", ev)
			}
			m.Update(connEventMsg{c, ev})
			signal(readyFile)
			ev = next()
			if ev.Prompt == nil {
				t.Fatalf("second event: %+v", ev)
			}
			m.Update(connEventMsg{c, ev})
			if _, ok := m.ov.(*prompt); !ok {
				t.Fatalf("overlay %T, want prompt", m.ov)
			}
			signal(exitFile)
			ev = next()
			if !ev.Exited {
				t.Fatalf("third event: %+v", ev)
			}
			m.Update(connEventMsg{c, ev})
			if len(m.asks) != 0 || m.ov != nil {
				t.Fatalf("exited session kept %d questions and overlay %T", len(m.asks), m.ov)
			}
		})
	}
}

func TestExitedPromptRevealsWaitingConnection(t *testing.T) {
	for _, question := range []bool{false, true} {
		dead := &connecting{label: "old", asked: map[string]bool{}}
		live := &connecting{label: "new", asked: map[string]bool{}}
		m := &model{conn: live, tabs: []*tab{{root: &node{p: &pane{c: dead, done: true}}}}}
		m.askSSH(dead, &app.Prompt{Text: "old PIN:", Kind: app.PromptSecret})
		if question {
			m.askSSH(live, &app.Prompt{Text: "new PIN:", Kind: app.PromptSecret})
		}
		m.showAsk()
		if question {
			p, ok := m.ov.(*prompt)
			if !ok || p.label != "new PIN" || len(m.asks) != 1 {
				t.Fatalf("overlay %T, questions %d", m.ov, len(m.asks))
			}
		} else if m.ov != live || len(m.asks) != 0 {
			t.Fatalf("overlay %T, questions %d", m.ov, len(m.asks))
		}
	}
}

func TestHostKeyPromptPages(t *testing.T) {
	m := &model{}
	fingerprint := "SHA256:" + strings.Repeat("a", 43)
	q := "ED25519 key fingerprint is " + fingerprint + "."
	m.askSSH(&connecting{label: "web"}, &app.Prompt{Kind: app.PromptYesNo, Text: q})
	p := m.ov.(*prompt)
	p.in.SetValue("n")
	first := p.view(14, 6)
	if len(first) != 6 || !strings.Contains(first[4], "1/2") {
		t.Fatalf("first page: %q", first)
	}
	for range 2 {
		p.update(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	last := p.view(14, 6)
	if len(last) != len(first) || last[5] != first[5] || !strings.Contains(last[4], "2/2") {
		t.Fatalf("last page: %q", last)
	}
	if strings.Join(first[:4], "")+strings.Join(last[:4], "") != q {
		t.Fatalf("incomplete question: %q %q", first, last)
	}
	p.update(m, tea.KeyPressMsg{Code: tea.KeyPgUp})
	if !slices.Equal(p.view(14, 6), first) || p.in.Value() != "n" || m.ov != p {
		t.Fatal("paging changed the answer or failed to return to the first page")
	}
	p.update(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if !strings.Contains(strings.Join(p.view(100, 10), "\n"), q) {
		t.Fatal("larger window did not show the full question")
	}
}

func TestPromptConfirmCancelAbortsBatch(t *testing.T) {
	c := &connecting{label: "web", asked: map[string]bool{}}
	m := &model{conn: c}
	m.askSSH(c, &app.Prompt{Text: "continue?", Kind: app.PromptConfirm})
	if _, ok := m.ov.(*confirm); !ok {
		t.Fatalf("overlay %T, want confirm", m.ov)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !c.aborted {
		t.Fatal("confirm cancel did not abort the batch")
	}
}

func TestPasswordOffersWaitForForm(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}} {
		t.Run(key.String(), func(t *testing.T) {
			m, mk := guestModel(t)
			if err := app.AddHost("app1", config.Host{Name: "web2", Host: "192.0.2.2"}); err != nil {
				t.Fatal(err)
			}
			m.reload("web2")
			m.Update(key)
			form := m.ov.(*hostForm)
			form.in[fName].SetValue("draft")
			form.in[fAddress].SetValue("192.0.2.4")
			for _, name := range []string{"web1", "web3"} {
				p := mk(name, "app1").focus
				p.s.Result = app.Result{Host: name, Authed: true, ManualPassword: true, Typed: "typed-pw"}
				m.Update(applyMsg(func(m *model) tea.Cmd { return m.closePane(p) }))
				if m.ov != form || form.in[fName].Value() != "draft" {
					t.Fatalf("draft replaced on %s exit by %T", name, m.ov)
				}
			}

			c := &connecting{label: "other", asked: map[string]bool{}}
			mk("other", "app1").focus.c = c
			m.askSSH(c, &app.Prompt{Text: "PIN:", Kind: app.PromptSecret})
			m.opens = []Options{{Filter: "draft"}}
			m.nextOpen()
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if hostsOf(t, "app1").Find("draft") == nil {
				t.Fatal("draft not saved")
			}
			if p, ok := m.ov.(*prompt); !ok || p.label != "PIN" {
				t.Fatalf("expected waiting SSH question, got %T", m.ov)
			}
			checkQueuedPasswordOffers(t, m)
		})
	}
}

func checkQueuedPasswordOffers(t *testing.T, m *model) {
	t.Helper()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	for _, name := range []string{"web1", "web3"} {
		if q, ok := m.ov.(*confirm); !ok || !strings.Contains(q.text[0], name) {
			t.Fatalf("missing offer for %s, got %T", name, m.ov)
		}
		if m.filter.Value() != "" {
			t.Fatal("queued open ran before password offers")
		}
		m.Update(digitKey("n"))
	}
	if m.ov != nil || m.filter.Value() != "draft" {
		t.Fatalf("queued open did not resume: overlay %T, filter %q", m.ov, m.filter.Value())
	}
}

func TestPasswordOfferAfterAddressChange(t *testing.T) {
	m, mk := guestModel(t)
	if err := app.AddHost("app1", config.Host{Name: "web1", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m.reload("web1")
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	m.ov.(*hostForm).in[fAddress].SetValue("192.0.2.2")
	p := mk("web1", "app1").focus
	p.s.Result = app.Result{Host: "web1", Authed: true, ManualPassword: true, Typed: "typed-pw"}
	m.Update(applyMsg(func(m *model) tea.Cmd { return m.closePane(p) }))
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	m.Update(digitKey("y"))
	if m.ov != nil || !m.isErr || !strings.Contains(m.status, "password not stored") {
		t.Fatalf("accepted password for changed host: overlay %T, status %q", m.ov, m.status)
	}
}

func TestLoginReusesHostWithWarning(t *testing.T) {
	setup(t, "lab", "bad")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.connect(app.Request{Tenant: "lab", Target: "u@one.shell", Groups: []string{"ops"}})
	c := m.conn
	if c == nil || c.s == nil {
		t.Fatalf("connection not started: %q", m.status)
	}
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "one.shell", User: "u"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.HostsFile("bad"), []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.s.Events():
		if !ev.Authed {
			t.Fatalf("expected login, got %+v", ev)
		}
		m.connEvent(connEventMsg{c, ev})
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for session event")
	}
	if want := "added web to groups ops; warning: ssh_config generated without broken tenants"; !m.isErr || !strings.HasPrefix(m.status, want) {
		t.Fatalf("status %q, want %q", m.status, want)
	}
	if h := m.selected(); h == nil || h.Name != "web" {
		t.Fatalf("selected %+v", h)
	}
}

func TestMatchedAddressSkipsStalePasswordOffer(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1", User: "deploy"}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: "deploy@192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	s.Result = app.Result{Host: "web", Authed: true, ManualPassword: true, Typed: "typed-pw"}
	m.master = "test master phrase"
	if err := app.CreateVault(m.master); err != nil {
		t.Fatal(err)
	}
	m.connDone(s)
	if len(m.offers) != 1 {
		t.Fatal("missing offer for the original address")
	}
	store := m.offers[0].yes(m)
	m.offers = nil
	prev := h
	h.Host = "192.0.2.2"
	if err := app.UpdateHost("lab", prev, h); err != nil {
		t.Fatal(err)
	}
	m.Update(store())
	if has, err := app.HasPassword("lab", m.master, "web"); err != nil || has {
		t.Errorf("password stored after the host changed during unlock: %v", err)
	}
	m.connDone(s)
	if len(m.offers) != 0 {
		t.Fatal("offered to store the typed password for a changed host")
	}
}
