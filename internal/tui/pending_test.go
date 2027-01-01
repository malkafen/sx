package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestPrefixCancelsListOperator(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"d", "y"} {
		t.Run(op, func(t *testing.T) {
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(digitKey(op))
			m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			m.Update(digitKey(op))
			if m.ov != nil || m.yanked != nil || m.pending != op {
				t.Fatalf("prefix did not cancel %s", op)
			}
			m.Update(digitKey(op))
			if op == "d" && m.ov == nil || op == "y" && m.yanked == nil {
				t.Fatalf("%s%s ignored", op, op)
			}
		})
	}
}

func TestSelectionCancelsListOperator(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"alpha", "beta"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []string{"d", "y"} {
		for _, move := range []string{"click", "wheel", "keyboard"} {
			t.Run(op+"/"+move, func(t *testing.T) {
				m := New(Options{Tenant: "lab"}).(*model)
				defer m.shutdown()
				m.Update(digitKey(op))
				switch move {
				case "click":
					m.press(5, 5)
					m.release(5, 5)
				case "wheel":
					m.wheelList(false)
				case "keyboard":
					m.Update(digitKey("j"))
				}
				if m.selected().Name != "beta" {
					t.Fatal("selection did not move")
				}
				m.Update(digitKey(op))
				if m.ov != nil || m.yanked != nil || m.pending != op {
					t.Fatalf("%s carried over to the next host", op)
				}
			})
		}
	}
}
