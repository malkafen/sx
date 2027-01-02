package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/vault"
)

const loginTestMaster = "test master phrase"

func vaultLogin(t *testing.T) (*model, app.Request) {
	t.Helper()
	setup(t, "lab")
	t.Setenv("PATH", filepath.Dir(app.SSHProg)+":"+os.Getenv("PATH"))
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetPassword("lab", loginTestMaster, "web", "synthetic password"); err != nil {
		t.Fatal(err)
	}
	vault.Forget()
	t.Cleanup(vault.Forget)
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.retype = "web"
	return m, app.Request{Tenant: "lab", Target: "web"}
}

func TestConnectUnlockStartsSSH(t *testing.T) {
	m, r := vaultLogin(t)
	m.connect(r)
	c := m.conn
	p := m.ov.(*prompt)
	if p.ttl != "connect web" || c.s != nil || c.frame != 1 {
		t.Fatal("unexpected state before unlock")
	}
	finish := p.submit(m, loginTestMaster)().(applyMsg)
	if c.s != nil || !p.busy {
		t.Fatal("started before applying the result")
	}
	if finish(m) == nil || c.s == nil || m.conn != c || m.ov != c {
		t.Fatalf("login did not start: %q", m.status)
	}
}

func TestConnectCancelStopsBatch(t *testing.T) {
	m, r := vaultLogin(t)
	b := &batch{n: 2, reqs: []app.Request{r}}
	m.batch = b
	m.connect(r)
	c := m.conn
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	checkCancelledLogin(t, m, c, b)
}

func checkCancelledLogin(t *testing.T, m *model, c *connecting, b *batch) {
	t.Helper()
	checkStatus(t, m, "not connected: cancelled", true)
	if !c.aborted || c.ctx.Err() == nil || c.s != nil || m.conn != nil || m.ov != nil {
		t.Fatal("cancelled login still active")
	}
	if m.batch != nil || len(b.reqs) != 1 || len(b.fails) != 0 {
		t.Fatal("continued the batch or recorded a failure")
	}
	checkLoginInput(t, m)
}

func checkLoginInput(t *testing.T, m *model) {
	t.Helper()
	if m.filter.Value() != "web" || !m.typing || m.retype != "" {
		t.Fatalf("filter %q, typing %v, retype %q", m.filter.Value(), m.typing, m.retype)
	}
}

func TestConnectProbeResult(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fail, abort bool
	}{
		{"continue on failure", true, false},
		{"cancel before error", true, true},
		{"cancel before success", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r := vaultLogin(t)
			if tc.fail {
				if err := os.WriteFile(app.SSHProg, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			m.master = loginTestMaster
			b := &batch{n: 2, reqs: []app.Request{r}}
			m.batch = b
			cmd := m.connect(r)
			c := m.conn
			finish := runLoginProbe(t, cmd)
			if tc.abort {
				m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEsc})
				if !c.aborted || c.ctx.Err() == nil {
					t.Fatal("probe still active after escape")
				}
			}
			next := finish(m)
			if tc.abort {
				if next != nil {
					t.Fatal("cancelled login returned a command")
				}
				checkCancelledLogin(t, m, c, b)
				return
			}
			checkNextLogin(t, m, c, b)
			runLoginProbe(t, next)
		})
	}
}

func runLoginProbe(t *testing.T, cmd tea.Cmd) applyMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("missing login command")
	}
	commands, ok := cmd().(tea.BatchMsg)
	if !ok || len(commands) != 2 {
		t.Fatal("expected a tick and a login probe")
	}
	result, ok := commands[1]().(applyMsg)
	if !ok || result == nil {
		t.Fatal("missing login probe result")
	}
	return result
}

func checkNextLogin(t *testing.T, m *model, c *connecting, b *batch) {
	t.Helper()
	if len(b.fails) != 1 || !strings.HasPrefix(b.fails[0], "not connected: ssh -G ") {
		t.Fatalf("batch failures %q", b.fails)
	}
	if c.ctx.Err() == nil || c.s != nil || m.conn == nil || m.conn == c || m.batch != b || len(b.reqs) != 0 {
		t.Fatal("did not move to the next login")
	}
	checkLoginInput(t, m)
}

func TestConnEventStaleLogin(t *testing.T) {
	stale := &connecting{label: "old"}
	current := &connecting{label: "new"}
	m := &model{conn: current, ov: current, retype: "draft"}
	m.setSlip("prior")
	for _, ev := range []app.Event{{Authed: true}, {Exited: true}, {Prompt: &app.Prompt{Kind: app.PromptNotice, Text: "notice"}}, {}} {
		if m.connEvent(connEventMsg{stale, ev}) != nil {
			t.Fatal("resumed an old login")
		}
	}
	if m.conn != current || m.ov != current || m.retype != "draft" || stale.notice != "" || len(m.asks) != 0 {
		t.Fatal("old login changed the current connection")
	}
	checkLoginStatus(t, m, loginStatus{"prior", 1, true, true})
}

func TestConnEventFailedTenant(t *testing.T) {
	for _, tc := range []struct {
		name   string
		batch  *batch
		tenant string
	}{
		{"single", nil, "ops"},
		{"batch", &batch{n: 1}, "ops"},
		{"restore", &batch{n: 1, keep: true, what: "restored"}, "lab"},
		{"reconnect", &batch{n: 1, redo: &pane{s: &app.Session{Host: "web"}, done: true}}, "lab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab", "ops")
			s := app.Restored(app.Request{Tenant: "ops", Target: "web"}, true)
			s.Host = "web"
			s.Result = app.Result{Host: "web", Code: 255, LastLine: "refused"}
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			c := &connecting{s: s, ctx: ctx, stop: stop}
			m := New(Options{Tenant: "lab"}).(*model)
			m.conn, m.ov, m.batch, m.retype = c, c, tc.batch, "web"
			m.connEvent(connEventMsg{c, app.Event{Exited: true}})
			if m.tenant != tc.tenant || m.conn != nil || m.batch != nil || m.ov != nil || ctx.Err() == nil {
				t.Fatalf("tenant %q, connection %p, batch %p, overlay %T, context error %v", m.tenant, m.conn, m.batch, m.ov, ctx.Err())
			}
			checkLoginInput(t, m)
		})
	}
}

func TestConnectCancelBeforeMasterRetry(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEsc}, {Code: 'c', Mod: tea.ModCtrl}} {
		t.Run(key.String(), func(t *testing.T) {
			m, r := vaultLogin(t)
			m.master = "expired master phrase"
			b := &batch{n: 2, reqs: []app.Request{r}}
			m.batch = b
			result := runLoginProbe(t, m.connect(r))
			c := m.conn
			m.Update(key)
			m.Update(result)
			checkCancelledLogin(t, m, c, b)
			if m.master != "" {
				t.Fatal("kept the rejected master password")
			}
			m.connect(r)
			completeMasterPrompt(t, m)
		})
	}
}

func TestConnectStaleMasterRetry(t *testing.T) {
	m, r := vaultLogin(t)
	m.master = "expired master phrase"
	result := runLoginProbe(t, m.connect(r))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.endConn(m.conn)
	m.master = ""
	m.connect(r)
	current, question := m.conn, m.ov
	m.Update(result)
	if m.conn != current || m.ov != question {
		t.Fatal("late result replaced the new login or its prompt")
	}
	completeMasterPrompt(t, m)
}

func TestConnectActiveMasterRetry(t *testing.T) {
	m, r := vaultLogin(t)
	m.master = "expired master phrase"
	result := runLoginProbe(t, m.connect(r))
	m.Update(result)
	completeMasterPrompt(t, m)
}

func completeMasterPrompt(t *testing.T, m *model) {
	t.Helper()
	p, ok := m.ov.(*prompt)
	if !ok || p.label != "master password" || p.busy {
		t.Fatalf("expected a master password prompt, got %T", m.ov)
	}
	c := m.conn
	m.Update(p.submit(m, loginTestMaster)())
	if m.conn != c || m.ov != c || c.s == nil || m.master != loginTestMaster {
		t.Fatalf("login did not start after unlock: %q", m.status)
	}
}
