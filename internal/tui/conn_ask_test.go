package tui

import (
	"slices"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

func TestSSHAskMixedQueue(t *testing.T) {
	gone, background, done, current := &connecting{}, &connecting{}, &connecting{}, &connecting{}
	m := &model{conn: current, tabs: []*tab{
		{root: &node{p: &pane{c: background}}},
		{root: &node{p: &pane{c: done, done: true}}},
	}}
	for _, c := range []*connecting{gone, background, done, current} {
		m.askSSH(c, &app.Prompt{Kind: app.PromptConfirm, Text: "Continue?"})
	}
	before := m.asks
	want := []sshAsk{before[1], before[3]}
	if m.ov != before[0].o {
		t.Fatal("first question not shown")
	}
	m.showAsk()
	if !slices.Equal(m.asks, want) || m.ov != want[0].o {
		t.Fatalf("kept %d questions, overlay %T", len(m.asks), m.ov)
	}
	for _, a := range before[len(want):] {
		if a != (sshAsk{}) {
			t.Fatal("removed question retained")
		}
	}
	m.ov = want[1].o
	m.showAsk()
	if m.ov != want[1].o {
		t.Fatal("replaced a visible question")
	}
}

func TestSSHAskCancelBackground(t *testing.T) {
	for _, kind := range []string{app.PromptConfirm, app.PromptYesNo, app.PromptSecret} {
		t.Run(kind, func(t *testing.T) {
			current := &connecting{label: "web"}
			background := &connecting{label: "db", asked: map[string]bool{}}
			m := &model{conn: current, ov: current}
			m.tabs = []*tab{{root: &node{p: &pane{c: background}}}}
			m.askSSH(background, &app.Prompt{Kind: kind, Text: "Continue?"})
			m.askSSH(current, &app.Prompt{Kind: app.PromptConfirm, Text: "Ready?"})
			if m.ov.title() != "connecting to db" {
				t.Fatalf("background question title %q", m.ov.title())
			}
			next := m.asks[1].o
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if current.aborted || background.aborted || m.conn != current {
				t.Fatal("cancelling a background question interrupted a connection")
			}
			if len(m.asks) != 1 || m.ov != next {
				t.Fatalf("%d questions, overlay %T", len(m.asks), m.ov)
			}
		})
	}
}

func TestSSHAskNotices(t *testing.T) {
	current, background := &connecting{label: "web"}, &connecting{label: "db"}
	m := &model{conn: current, ov: current}
	m.setStatus("prior", false)
	notice := &app.Prompt{Kind: app.PromptNotice, Text: "Touch the key"}
	if m.askSSH(current, notice) != nil || current.notice != notice.Text {
		t.Fatal("missing login notice")
	}
	checkStatus(t, m, "prior", false)
	if m.askSSH(background, notice) != nil || background.notice != notice.Text {
		t.Fatal("missing background notice")
	}
	checkStatus(t, m, "db: Touch the key", false)
	if m.ov != current || len(m.asks) != 0 {
		t.Fatal("notice queued a question")
	}
}

func TestSSHAskSecretRetry(t *testing.T) {
	web := &connecting{label: "web", asked: map[string]bool{}}
	another := &connecting{label: "web", asked: map[string]bool{}}
	m := &model{}
	for _, tc := range []struct {
		c                 *connecting
		line, label, want string
	}{
		{web, "First", "PIN", ""},
		{web, "Second", "PIN", ""},
		{web, "First", "Code", ""},
		{web, "First", "PIN", "the previous answer was refused, try again"},
		{another, "First", "PIN", ""},
	} {
		m.conn, m.ov = tc.c, tc.c
		q := &app.Prompt{Kind: app.PromptSecret, Text: tc.line + "\n  " + tc.label + ":  "}
		if m.askSSH(tc.c, q) == nil {
			t.Fatal("no blink command")
		}
		p := m.ov.(*prompt)
		if p.label != tc.label || p.ttl != "connecting to "+tc.c.label || !slices.Equal(p.text, []string{tc.line}) {
			t.Fatalf("prompt %q %q %q", p.ttl, p.label, p.text)
		}
		if p.in.EchoMode != textinput.EchoPassword || p.err != tc.want {
			t.Fatalf("echo mode %d, error %q", p.in.EchoMode, p.err)
		}
		p.submit(m, "sample")
		if m.ov != tc.c || len(m.asks) != 0 {
			t.Fatal("did not return to the login")
		}
	}
}

func TestSSHAskHostKeyAnswer(t *testing.T) {
	for _, answer := range []string{"n", "SHA256:example", "MD5:example"} {
		t.Run(answer, func(t *testing.T) {
			c := &connecting{label: "web"}
			m := &model{conn: c}
			if m.askSSH(c, &app.Prompt{Kind: app.PromptYesNo, Text: "Check key?"}) == nil {
				t.Fatal("no blink command")
			}
			p := m.ov.(*prompt)
			if p.in.EchoMode != textinput.EchoNormal || p.label != "yes / no / fingerprint" {
				t.Fatal("unexpected host key input")
			}
			p.submit(m, "maybe")
			if p.err != "\"maybe\": type yes, no or the fingerprint (SHA256:…)" || m.ov != p || len(m.asks) != 1 {
				t.Fatalf("invalid answer: %q", p.err)
			}
			p.submit(m, answer)
			if c.aborted || m.ov != c || len(m.asks) != 0 {
				t.Fatal("valid answer did not resume login")
			}
		})
	}
}
