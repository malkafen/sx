package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
