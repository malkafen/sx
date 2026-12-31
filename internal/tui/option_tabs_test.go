package tui

import (
	"bytes"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestEditOptionTabs(t *testing.T) {
	setup(t, "lab")
	value := "LABEL='red\tblue'"
	h := config.Host{Name: "web", Host: "192.0.2.1", Options: map[string]string{"SetEnv": value}}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	alias := func() []byte {
		t.Helper()
		data, err := os.ReadFile(paths.GeneratedSSHConfig())
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := alias()
	if !bytes.Contains(before, []byte("red\tblue")) {
		t.Fatal("missing literal tab before edit")
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	for _, note := range []string{"", "edited"} {
		m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
		f := m.ov.(*hostForm)
		if f.dirty() {
			t.Error("unmodified form considered dirty")
		}
		if note != "" {
			f.in[fNote].SetValue(note)
		}
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if m.ov != nil {
			t.Fatalf("save failed: %s", f.err)
		}
		got := hostsOf(t, "lab").Find("web")
		if got.Note != note || got.Options["SetEnv"] != value || !bytes.Equal(before, alias()) {
			t.Errorf("save with note %q changed SetEnv to %q or changed the alias", note, got.Options["SetEnv"])
		}
	}
}

func TestEditAdjacentOption(t *testing.T) {
	setup(t, "lab")
	for _, v := range []string{"\tA=red\t\tblue\t", "A=red\tblue;B=\\t"} {
		h := config.Host{Name: "web", Host: "192.0.2.1", Options: map[string]string{"SetEnv": v}}
		f := newHostForm("edit", "lab", h.Name, h)
		f.in[fOptions].SetValue(f.in[fOptions].Value() + "; Compression=yes")
		got, _, err := f.host()
		if err != nil || got.Options["SetEnv"] != v || got.Options["Compression"] != "yes" {
			t.Errorf("options %q, %v", got.Options, err)
		}
		f.in[fOptions].SetValue("SetEnv=LABEL=edited")
		got, _, err = f.host()
		if err != nil || got.Options["SetEnv"] != "LABEL=edited" {
			t.Errorf("edited option %q, %v", got.Options, err)
		}
	}
}
