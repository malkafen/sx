package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestSearchClipboard(t *testing.T) {
	// The clipboard library chooses its executable at package initialization.
	if os.Getenv("SX_TEST_XCLIP") == "" {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "xclip"), []byte("#!/bin/sh\nprintf %s \"$SX_TEST_PASTE\"\n"), 0755); err != nil {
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
		paste, _ := m.searchKey(tea.KeyMsg{Type: tea.KeyCtrlV})
		m.Update(paste())
		if m.filter.Value() != q || len(m.shown) != 1 || m.shown[0].Name != "web2" {
			t.Fatalf("paste %q: filter %q, shown %v", q, m.filter.Value(), m.shown)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if r := m.target(); r == nil || r.Target != "web2" {
			t.Fatalf("paste %q: target %+v", q, r)
		}
	}
}
