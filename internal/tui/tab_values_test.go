package tui

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestHostFormTabValidation(t *testing.T) {
	setup(t, "lab")
	const path = "~/.ssh/test\tkey"
	for name, f := range map[string]*config.HostsFile{
		"host":     {Hosts: []config.Host{{Name: "web", Host: "192.0.2.1", Identity: path}}},
		"defaults": {Defaults: config.Preset{Identity: path}},
		"preset":   {Presets: map[string]config.Preset{"vpn": {Identity: path}}},
	} {
		if err := f.Validate(); err == nil || !strings.Contains(err.Error(), "identity") {
			t.Errorf("%s: expected invalid identity, got %v", name, err)
		}
	}
	data := "version: 1\nhosts:\n  - name: web\n    host: 192.0.2.1\n    options:\n      setenv: \"A='red\\tblue'\"\n"
	if err := os.WriteFile(paths.HostsFile("lab"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadHosts("lab"); err == nil || !strings.Contains(err.Error(), `write option as "SetEnv"`) {
		t.Fatalf("lowercase option in YAML: %v", err)
	}
}

func TestHostFormNoteAndOptionCase(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1", Note: "\twork\tnote\t", Options: map[string]string{"SetEnv": "A='red\tblue'"}}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	if f.dirty() {
		t.Error("tab in note made form dirty")
	}
	f.in[fOptions].SetValue("setenv=A='red blue'")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	got := hostsOf(t, "lab").Find(h.Name)
	if m.ov != nil || got.Note != h.Note || got.Options["SetEnv"] != h.Options["SetEnv"] {
		t.Error("saving an unchanged note or normalizing the option key lost tabs")
	}
}

func TestHostFormPartialTabEdit(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1", Options: map[string]string{"SetEnv": "A='red\tblue' B=1"}}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	file := paths.HostsFile("lab")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	f.in[fOptions].SetValue(strings.Replace(f.in[fOptions].Value(), "B=1", "B=2", 1))
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.ov != f || f.focus != fOptions || !strings.Contains(f.err, "tab") {
		t.Errorf("missing warning: %q", f.err)
	}
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, before) {
		t.Error("partial edit changed inventory")
	}
}

func TestEditNoteWithOuterTabs(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1", Note: "\tnote\t"}
	f := newHostForm("edit", "lab", h.Name, h)
	f.in[fNote].SetValue(" changed ")
	if _, field, err := f.host(); err == nil || field != fNote {
		t.Error("editing the word would drop surrounding tabs")
	}
	f.in[fNote].SetValue("changed")
	if got, _, err := f.host(); err != nil || got.Note != "changed" {
		t.Error("could not replace the note")
	}
}

func TestHostFormNoteWhitespace(t *testing.T) {
	for _, tc := range []struct {
		name, note, edit, want string
		port                   int
	}{
		{"unchanged", "  preserve  ", "", "  preserve  ", 0},
		{"port only", "  preserve  ", "", "  preserve  ", 2222},
		{"spaces only", "   ", "", "   ", 0},
		{"tabs and spaces", " \twork\t ", "", " \twork\t ", 2222},
		{"edited", "  preserve  ", "  updated  ", "updated", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, "lab")
			h := config.Host{Name: "web", Host: "192.0.2.1", Note: tc.note}
			if err := app.AddHost("lab", h); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			f := m.ov.(*hostForm)
			if tc.port != 0 {
				f.in[fPort].SetValue(strconv.Itoa(tc.port))
			}
			if tc.edit != "" {
				f.in[fNote].SetValue(tc.edit)
			}
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			got := hostsOf(t, "lab").Find(h.Name)
			if m.ov != nil || got == nil || got.Port != tc.port || got.Note != tc.want {
				t.Fatalf("want port %d, note %q, got %+v, form error %q", tc.port, tc.want, got, f.err)
			}
		})
	}
}
