package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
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
			exitFile := filepath.Join(t.TempDir(), "exit")
			t.Setenv("SX_TEST_EXIT", exitFile)
			t.Setenv("SX_TEST_CODE", tc.code)
			ssh := `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && { echo 'controlpath none'; exit 0; }; done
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
			ev := next()
			if !ev.Authed {
				t.Fatalf("first event: %+v", ev)
			}
			m.Update(connEventMsg{c, ev})
			ev = next()
			if ev.Prompt == nil {
				t.Fatalf("second event: %+v", ev)
			}
			m.Update(connEventMsg{c, ev})
			if _, ok := m.ov.(*prompt); !ok {
				t.Fatalf("overlay %T, want prompt", m.ov)
			}
			if err := os.WriteFile(exitFile, nil, 0o600); err != nil {
				t.Fatal(err)
			}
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
		p.update(m, tea.KeyMsg{Type: tea.KeyPgDown})
	}
	last := p.view(14, 6)
	if len(last) != len(first) || last[5] != first[5] || !strings.Contains(last[4], "2/2") {
		t.Fatalf("last page: %q", last)
	}
	if strings.Join(first[:4], "")+strings.Join(last[:4], "") != q {
		t.Fatalf("incomplete question: %q %q", first, last)
	}
	p.update(m, tea.KeyMsg{Type: tea.KeyPgUp})
	if !slices.Equal(p.view(14, 6), first) || p.in.Value() != "n" || m.ov != p {
		t.Fatal("paging changed the answer or failed to return to the first page")
	}
	p.update(m, tea.KeyMsg{Type: tea.KeyPgDown})
	if !strings.Contains(strings.Join(p.view(100, 10), "\n"), q) {
		t.Fatal("larger window did not show the full question")
	}
}
