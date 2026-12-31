package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestStaleHostForm(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1"}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	h.Host = "192.0.2.2"
	if err := app.UpdateHost("lab", f.orig, h); err != nil {
		t.Fatal(err)
	}
	f.in[fNote].SetValue("new note")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.ov != f || !strings.Contains(f.err, "changed") {
		t.Errorf("expected an edit conflict, got %q", f.err)
	}
	got := hostsOf(t, "lab").Find("web")
	if got == nil || got.Host != h.Host || got.Note != "" {
		t.Fatalf("overwrote concurrent change: %+v", got)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(digitKey("y"))
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if got := m.ov.(*hostForm).in[fAddress].Value(); got != h.Host {
		t.Fatalf("reopened with stale address %q", got)
	}
}

func TestHostFormPreservesUnrelatedEdits(t *testing.T) {
	setup(t, "lab")
	web := config.Host{Name: "web", Host: "192.0.2.1", Groups: []string{"lab"}, Options: map[string]string{"Compression": "yes"}}
	if err := app.AddHost("lab", web); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if err := app.AddHost("lab", config.Host{Name: "db", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	m.ov.(*hostForm).in[fNote].SetValue("note")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	got := hostsOf(t, "lab")
	if m.ov != nil || got.Find("db") == nil || got.Find("web").Note != "note" {
		t.Fatalf("unexpected edit result: %+v", got)
	}
}

func TestHostFormReloadsSelectedHost(t *testing.T) {
	setup(t, "lab")
	h := config.Host{Name: "web", Host: "192.0.2.1"}
	if err := app.AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	updated := h
	updated.Host = "192.0.2.2"
	if err := app.UpdateHost("lab", h, updated); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	f := m.ov.(*hostForm)
	if f.in[fAddress].Value() != updated.Host {
		t.Error("opened a stale address")
	}
	f.in[fNote].SetValue("note")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	got := hostsOf(t, "lab").Find("web")
	if m.ov != nil || got == nil || got.Host != updated.Host || got.Note != "note" {
		t.Fatal("could not edit the latest host")
	}
}

func TestHostFormMissingHost(t *testing.T) {
	setup(t, "lab")
	for _, name := range []string{"db", "web"} {
		if err := app.AddHost("lab", config.Host{Name: name, Host: name + ".example"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	if err := app.RemoveHost("lab", "db"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.ov != nil || !m.isErr || !strings.Contains(m.status, "db") {
		t.Fatal("expected an error for the deleted host")
	}
	if h := m.selected(); h == nil || h.Name != "web" {
		t.Fatal("list did not refresh after the deletion")
	}
}

func TestHostFormEmptyCollections(t *testing.T) {
	for _, field := range []string{"groups: []", "options: {}"} {
		t.Run(field, func(t *testing.T) {
			setup(t, "lab")
			data := "version: 1\nhosts:\n  - {name: web, host: 192.0.2.1, " + field + "}\n"
			if err := os.WriteFile(paths.HostsFile("lab"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
			if err := app.AddHost("lab", config.Host{Name: "db", Host: "192.0.2.2"}); err != nil {
				t.Fatal(err)
			}
			m.ov.(*hostForm).in[fNote].SetValue("note")
			m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			if m.ov != nil || hostsOf(t, "lab").Find("web").Note != "note" {
				t.Fatal("rejected an unchanged host after YAML omitted an empty field")
			}
		})
	}
}

func TestHostFormKeepsCurrentBinding(t *testing.T) {
	for _, required := range []bool{true, false} {
		setup(t, "lab")
		h := config.Host{Name: "web", Host: "192.0.2.1", Auth: "password", RequireBinding: !required}
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
		m := New(Options{Tenant: "lab"}).(*model)
		t.Cleanup(m.shutdown)
		m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
		h.RequireBinding = required
		if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{h}}); err != nil {
			t.Fatal(err)
		}
		m.ov.(*hostForm).in[fNote].SetValue("note")
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		got := hostsOf(t, "lab").Find("web")
		if m.ov != nil || got.RequireBinding != required || got.Note != "note" {
			t.Errorf("failed to preserve require_binding=%t while saving", required)
		}
	}
}

func TestHostFormRejectsChangedCollections(t *testing.T) {
	for _, change := range []config.Host{
		{Groups: []string{"ops"}}, {Options: map[string]string{"SetEnv": "LABEL=private"}},
	} {
		setup(t, "lab")
		h := config.Host{Name: "web", Host: "192.0.2.1"}
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
		m := New(Options{Tenant: "lab"}).(*model)
		t.Cleanup(m.shutdown)
		m.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
		change.Name, change.Host = h.Name, h.Host
		if err := app.UpdateHost("lab", h, change); err != nil {
			t.Fatal(err)
		}
		f := m.ov.(*hostForm)
		f.in[fPassword].SetValue("typed-pw")
		m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
		if m.ov != f || f.err != `host "web" changed, reopen the form` || app.VaultExists() {
			t.Error("expected a conflict without disclosing values or writing a password")
		}
	}
}
