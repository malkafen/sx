package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestConnectionSettingsConflict(t *testing.T) {
	for _, action := range []string{"defaults", "edit", "remove", "new", "deleted", "unrelated", "menu snapshot"} {
		t.Run(action, func(t *testing.T) {
			setup(t, "lab")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			name := "vpn"
			if action == "defaults" {
				name = ""
			}
			initial := config.Preset{User: "user"}
			newer := config.Preset{User: "user", Port: 2222}
			if action != "new" {
				must(app.SavePreset("lab", name, &initial))
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.connectionMenu()
			if action == "menu snapshot" {
				must(app.SavePreset("lab", name, &newer))
			}
			if name != "" {
				m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
			}
			m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			if action == "new" {
				m.ov.(*prompt).submit(m, name)
			}
			f := m.ov.(*hostForm)
			f.in[fUser].SetValue("deploy")
			switch action {
			case "deleted":
				must(app.SavePreset("lab", name, nil))
			case "unrelated":
				must(app.SavePreset("lab", "other", &newer))
			case "menu snapshot":
			case "new":
				must(app.SavePreset("lab", name, &config.Preset{}))
			default:
				must(app.SavePreset("lab", name, &newer))
			}
			read := func() []byte { b, err := os.ReadFile(paths.HostsFile("lab")); must(err); return b }
			before := read()
			if action == "remove" {
				m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
				m.Update(digitKey("y"))
				if !m.isErr || !strings.Contains(m.status, "changed") {
					t.Error("missing deletion conflict")
				}
			} else {
				m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
				if action == "unrelated" {
					presets := hostsOf(t, "lab").Presets
					if m.ov != nil || presets["other"] != newer || presets[name].User != "deploy" {
						t.Error("failed to keep independent edits")
					}
					return
				}
				if m.ov != f || !strings.Contains(f.err, "changed") {
					t.Error("expected an open form with an edit conflict")
				}
			}
			if !bytes.Equal(before, read()) {
				t.Error("changed inventory after conflict")
			}
		})
	}
}

func TestPresetUsesCurrentInheritanceHints(t *testing.T) {
	setup(t, "lab")
	if err := app.SavePreset("lab", "vpn", &config.Preset{User: "user"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	m.connectionMenu()
	if err := app.SavePreset("lab", "", &config.Preset{Port: 2222}); err != nil {
		t.Fatal(err)
	}
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	f := m.ov.(*hostForm)
	f.inheritHints()
	if got := f.in[fPort].Placeholder; got != "2222 (tenant)" {
		t.Errorf("port hint %q", got)
	}
	f.in[fUser].SetValue("deploy")
	f.saveSettings(m)
	cfg := hostsOf(t, "lab")
	if cfg.Presets["vpn"].User != "deploy" || cfg.Defaults.Port != 2222 {
		t.Error("lost concurrent defaults")
	}
}

func selectConnectionSettings(t *testing.T, m *model) {
	t.Helper()
	u := m.ov.(*menu)
	u.cur = menuItemIndex(t, u, "connection defaults & presets")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestSettingsInventoryMissingAtMenu(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "app", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	path := paths.HostsFile("lab")
	ctrlT := tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
	m.Update(ctrlT)
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	selectConnectionSettings(t, m)
	checkMissingSettingsInventory(t, m, path)
	if err := os.Rename(path+".offline", path); err != nil {
		t.Fatal(err)
	}
	m.Update(ctrlT)
	selectConnectionSettings(t, m)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.ov.(*hostForm).in[fUser].SetValue("deploy")
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	f := hostsOf(t, "lab")
	if f.Defaults.User != "deploy" || f.Find("app") == nil {
		t.Fatalf("failed to save defaults after restoring hosts.yaml: %q", m.status)
	}
}

func checkMissingSettingsInventory(t *testing.T, m *model, path string) {
	t.Helper()
	if m.ov != nil || !m.isErr || !strings.Contains(m.status, "hosts.yaml") {
		t.Fatalf("expected inventory error, got %T and %q", m.ov, m.status)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("recreated inventory: %v", err)
	}
	if h := m.selected(); h == nil || h.Name != "app" {
		t.Fatal("lost selected host")
	}
	aliases, err := os.ReadFile(paths.GeneratedSSHConfig())
	if err != nil || !bytes.Contains(aliases, []byte("lab.app")) {
		t.Fatalf("lost alias: %q, %v", aliases, err)
	}
}

func TestSettingsInventoryRemoved(t *testing.T) {
	for _, mode := range []string{"tenant", "inventory"} {
		for _, field := range []string{"defaults", "new"} {
			t.Run(mode+"/"+field, func(t *testing.T) {
				setup(t, "lab")
				m := New(Options{Tenant: "lab"}).(*model)
				t.Cleanup(m.shutdown)
				m.connectionMenu()
				if field == "new" {
					m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
				}
				m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
				if field == "new" {
					m.ov.(*prompt).submit(m, "vpn")
				}
				f := m.ov.(*hostForm)
				f.in[fUser].SetValue("deploy")
				path := paths.HostsFile("lab")
				if mode == "tenant" {
					if err := app.RemoveTenant("lab"); err != nil {
						t.Fatal(err)
					}
					path = paths.TenantDir("lab")
				} else if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
				if m.ov != f || f.err == "" || f.in[fUser].Value() != "deploy" {
					t.Error("missing conflict or discarded input")
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("recreated %s: %v", mode, err)
				}
				if mode == "inventory" {
					if err := app.SavePreset("lab", "other", &config.Preset{Port: 2222}); err != nil {
						t.Fatal(err)
					}
					if hostsOf(t, "lab").Presets["other"].Port != 2222 {
						t.Error("initial creation failed")
					}
				}
			})
		}
	}
}

func TestSettingsInitiallyMissingInventory(t *testing.T) {
	for _, mode := range []string{"create", "deleted", "other preset", "conflict", "broken link"} {
		for _, field := range []string{"defaults", "new"} {
			t.Run(mode+"/"+field, func(t *testing.T) {
				setup(t, "lab")
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				path := paths.HostsFile("lab")
				must(os.Remove(path))
				m := New(Options{Tenant: "lab"}).(*model)
				t.Cleanup(m.shutdown)
				m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
				selectConnectionSettings(t, m)
				name := ""
				if field == "new" {
					name = "vpn"
					m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
				}
				m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
				if field == "new" {
					m.ov.(*prompt).submit(m, name)
				}
				f := m.ov.(*hostForm)
				f.in[fUser].SetValue("deploy")
				switch mode {
				case "deleted":
					must(app.RemoveTenant("lab"))
				case "other preset":
					must(app.SavePreset("lab", "other", &config.Preset{Port: 2222}))
				case "conflict":
					must(app.SavePreset("lab", name, &config.Preset{User: "user"}))
				case "broken link":
					must(os.Symlink("missing", path))
				}
				m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
				switch mode {
				case "deleted":
					if m.ov != f || f.err == "" || config.TenantExists("lab") {
						t.Error("recreated deleted tenant")
					}
				case "broken link":
					if _, err := os.Readlink(path); m.ov != f || f.err == "" || err != nil {
						t.Error("replaced dangling link")
					}
				default:
					saved := hostsOf(t, "lab")
					want := "deploy"
					if mode == "conflict" {
						want = "user"
						if m.ov != f || f.err == "" {
							t.Error("missing conflict")
						}
					} else if m.ov != nil {
						t.Errorf("unexpected failure: %s", f.err)
					}
					got := saved.Defaults
					if field == "new" {
						got = saved.Presets[name]
					}
					if got.User != want || (mode == "other preset" && saved.Presets["other"].Port != 2222) {
						t.Error("incorrect settings")
					}
				}
			})
		}
	}
}

func TestUnsavedPresetDeletion(t *testing.T) {
	for _, state := range []string{"missing", "commented"} {
		t.Run(state, func(t *testing.T) {
			setup(t, "lab")
			path := paths.HostsFile("lab")
			const original = "# keep this comment\nversion: 1\nhosts: []\n"
			if state == "missing" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			defer m.shutdown()
			m.connectionMenu()
			runMenuItem(t, m, m.ov, "+ new preset…")
			m.ov.(*prompt).submit(m, "qa")
			f := m.ov.(*hostForm)
			if strings.Contains(f.hints(), "ctrl+d") {
				t.Error("advertised deletion of an unsaved preset")
			}
			m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
			if m.ov != f {
				t.Error("left the new preset form on Ctrl+D")
				m.Update(digitKey("y"))
			} else {
				m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			}
			data, err := os.ReadFile(path)
			if state == "missing" {
				if !os.IsNotExist(err) {
					t.Errorf("created inventory: %v", err)
				}
			} else if err != nil || string(data) != original {
				t.Errorf("changed inventory: %q, %v", data, err)
			}
		})
	}
}
