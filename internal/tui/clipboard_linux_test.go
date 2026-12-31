package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestSearchClipboard(t *testing.T) {
	// The clipboard library chooses its executable at package initialization.
	if os.Getenv("SX_TEST_XCLIP") == "" {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "xclip"), []byte("#!/bin/sh\n[ -z \"$SX_TEST_CLIP_FAIL\" ] || exit 1\nprintf %s \"$SX_TEST_PASTE\"\n"), 0755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestSearchClipboard$")
		cmd.Env = append(os.Environ(), "SX_TEST_XCLIP=1", "PATH="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	setup(t, "lab")
	for _, h := range []config.Host{{Name: "web1", Host: "10.0.0.1"}, {Name: "web2", Host: "10.0.0.2"}} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"eb2", "web2"} {
		t.Setenv("SX_TEST_PASTE", q)
		m := New(Options{Tenant: "lab"}).(*model)
		m.search(true)
		paste, _ := m.searchKey(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
		m.Update(paste())
		if m.filter.Value() != q || len(m.shown) != 1 || m.shown[0].Name != "web2" {
			t.Fatalf("paste %q: filter %q, shown %v", q, m.filter.Value(), m.shown)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if r := m.target(); r == nil || r.Target != "web2" {
			t.Fatalf("paste %q: target %+v", q, r)
		}
	}

	t.Setenv("SX_TEST_PASTE", "web2")
	ctrlV := tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	esc := tea.KeyPressMsg{Code: tea.KeyEsc}
	t.Run("pending search", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		m.search(true)
		_, paste := m.Update(ctrlV)
		m.Update(enter)
		m.Update(enter)
		m.release(5, 4)
		m.release(5, 4)
		if !m.typing || m.conn != nil || m.ov != nil {
			t.Fatal("submitted before clipboard reply")
		}
		m.Update(paste())
		if m.selected().Name != "web2" || m.pasting != nil {
			t.Fatal("paste did not complete")
		}
	})
	t.Run("search to form", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		m.search(true)
		_, paste := m.Update(ctrlV)
		m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		f := m.ov.(*hostForm)
		m.Update(paste())
		if f.dirty() || m.filter.Value() != "" || m.pasting != nil {
			t.Fatal("paste followed focus to form")
		}
	})
	t.Run("form field", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		f := m.ov.(*hostForm)
		_, paste := m.Update(ctrlV)
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if f.err != "" || m.ov != f {
			t.Fatal("saved before clipboard reply")
		}
		m.Update(paste())
		if f.in[fName].Value() != "web2" || f.in[fName].Focused() || f.in[fAddress].Value() != "" || !f.in[fAddress].Focused() {
			t.Fatal("paste left its field or took focus")
		}
	})
	t.Run("prompt", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		p := newPrompt("test", "value", true)
		m.ov = p
		got := ""
		p.submit = func(m *model, v string) tea.Cmd { got = v; return nil }
		p.in.SetValue("a")
		_, paste := m.Update(ctrlV)
		m.Update(enter)
		if got != "" {
			t.Fatal("submitted prompt before clipboard reply")
		}
		m.Update(paste())
		m.Update(enter)
		if got != "aweb2" {
			t.Fatal("prompt lost paste")
		}
	})
	t.Run("reopened search", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		m.search(true)
		_, old := m.Update(ctrlV)
		m.Update(esc)
		m.search(true)
		_, next := m.Update(ctrlV)
		m.Update(old())
		if m.filter.Value() != "" || m.pasting == nil {
			t.Fatal("old reply replaced new paste")
		}
		m.Update(next())
		if m.filter.Value() != "web2" {
			t.Fatal("new paste missing")
		}
	})

	t.Run("overlay opens during paste request", func(t *testing.T) {
		m := New(Options{Tenant: "lab"}).(*model)
		m.search(true)
		m.offers = []*confirm{{ttl: "offer"}}
		_, paste := m.Update(ctrlV)
		if m.ov == nil || m.pasting != nil {
			t.Fatal("overlay did not cancel paste")
		}
		m.Update(esc)
		m.Update(paste())
		if m.filter.Value() != "" {
			t.Fatal("paste survived overlay")
		}
	})
	t.Run("read failure", func(t *testing.T) {
		t.Setenv("SX_TEST_CLIP_FAIL", "1")
		m := New(Options{Tenant: "lab"}).(*model)
		m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		_, paste := m.Update(ctrlV)
		m.Update(paste())
		if m.pasting != nil || m.status != "clipboard read failed" {
			t.Fatal("clipboard error left form stuck")
		}
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if m.ov.(*hostForm).err == "" {
			t.Fatal("form still blocked")
		}
	})
}
