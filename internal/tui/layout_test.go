package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestQwerty(t *testing.T) {
	for in, want := range map[string]string{
		"т": "n", "Т": "N", "з": "p", "ж": ";", "Ж": ":", "Э": "\"", "х": "[", "б": ",", "Ю": ">",
		"Ро": "Hj", "n": "n", "?": "?", "ё": "ё", "№": "№",
	} {
		if got := qwerty(digitKey(in)).String(); got != want {
			t.Errorf("qwerty(%q) = %q, want %q", in, got, want)
		}
	}
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.Update(tea.PasteMsg{Content: "т"})
	if m.filter.Value() != "т" {
		t.Errorf("a paste was mapped to %q", m.filter.Value())
	}
	if k := qwerty(tea.KeyPressMsg{Code: tea.KeyEnter}); k.Code != tea.KeyEnter {
		t.Errorf("enter became %v", k)
	}
}

// TestRussianLayoutKeys covers command keys typed in the Russian layout:
// the host list, the search line keeping the text, prefix commands, a
// confirmation and a menu.
func TestRussianLayoutKeys(t *testing.T) {
	setup(t, "lab")
	for _, n := range []string{"web1", "web2", "web3"} {
		if err := app.AddHost("lab", config.Host{Name: n, Host: "10.0.1.15"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	press := func(keys ...string) {
		for _, k := range keys {
			m.Update(digitKey(k))
		}
	}
	if press("о", "о"); m.cur != 2 {
		t.Fatalf("о о in the list: cur %d", m.cur)
	}
	if press("л"); m.cur != 1 {
		t.Fatalf("л in the list: cur %d", m.cur)
	}
	if press(".", "в", "б"); m.typing || m.filter.Value() != "" {
		t.Fatalf("letters in the list: typing %v filter %q", m.typing, m.filter.Value())
	}
	if press("/", "в", "б"); m.filter.Value() != "вб" {
		t.Fatalf("search line: %q, want the text as typed", m.filter.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	m.tenant = ""
	for range 2 {
		tb := &tab{name: "t", root: &node{p: &pane{}}, num: m.nextTabNum("")}
		m.insertTab(tb)
	}
	m.switchTab(1)
	prefix := func(k string) {
		m.prefix = true
		m.key(digitKey(k))
	}
	if prefix("т"); m.active != 2 {
		t.Fatalf("prefix т: active %d", m.active)
	}
	if prefix("з"); m.active != 1 {
		t.Fatalf("prefix з: active %d", m.active)
	}
	if prefix("ж"); m.active != 2 {
		t.Fatalf("prefix ж: active %d", m.active)
	}
	if prefix("ь"); m.active != 0 {
		t.Fatalf("prefix ь: active %d", m.active)
	}

	yes := false
	m.ov = &confirm{yes: func(*model) tea.Cmd { yes = true; return nil }}
	if m.ov.update(m, digitKey("н")); !yes || m.ov != nil {
		t.Fatalf("н in a confirmation: yes %v overlay %v", yes, m.ov)
	}
	nop := func(*model) tea.Cmd { return nil }
	u := &menu{items: []menuItem{{run: nop}, {run: nop}, {run: nop}}}
	m.ov = u
	if u.update(m, digitKey("о")); u.cur != 1 {
		t.Fatalf("о in a menu: cur %d", u.cur)
	}
	if u.update(m, digitKey("й")); m.ov != nil {
		t.Fatal("й did not close the menu")
	}

	x := &text{lines: make([]string, 10), h: 3}
	m.ov = x
	if x.update(m, digitKey("о")); x.top != 1 {
		t.Fatalf("о in a text window: top %d", x.top)
	}
	p := newPrompt("rename tab", "name", false)
	m.ov = p
	p.update(m, digitKey("тест"))
	if p.in.Value() != "тест" {
		t.Fatalf("prompt: %q, want the text as typed", p.in.Value())
	}
}
