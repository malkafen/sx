package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestTypedSavedSelection(t *testing.T) {
	for _, tc := range []struct {
		mode, line string
		allow      bool
	}{
		{"visible", "web1 @vpn", false},
		{"hidden", "web1 @vpn", false},
		{"port", "web1 -p 2222", false},
		{"gateway", "web1 @vpn", false},
		{"jump", "web1 -J gate", false},
		{"preset", "web1 @vpn", false},
		{"inserted", "web1 @vpn", false},
		{"deleted", "web1 @vpn", false},
		{"unrelated", "web1 @vpn", true},
		{"literal", "user@192.0.2.10", true},
		{"address jump", "user@192.0.2.10 -J gate", false},
		{"address preset", "user@192.0.2.10 @vpn", false},
		{"compatible", "user@192.0.2.1", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{
				Presets: map[string]config.Preset{"vpn": {Jump: "gate"}},
				Hosts: []config.Host{
					{Name: "gate", Host: "192.0.2.2"},
					{Name: "other", Host: "192.0.2.3"},
				},
			}
			web := config.Host{Name: "web1", Host: "192.0.2.1", User: "user"}
			if tc.mode == "compatible" {
				web.Jump = "gate"
			}
			if tc.mode == "visible" {
				web.Groups = []string{"vpn"}
			}
			if tc.mode != "inserted" {
				f.Hosts = append(f.Hosts, web)
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(digitKey("/" + tc.line))
			if !m.searchConnects() || (tc.mode == "visible" && len(m.shown) != 1) || (tc.mode == "hidden" && len(m.shown) != 0) {
				t.Fatalf("search %q, %d rows", m.filter.Value(), len(m.shown))
			}
			switch tc.mode {
			case "inserted":
				f.Hosts = append(f.Hosts, web)
			case "deleted":
				f.Remove("web1")
			case "gateway", "jump", "address jump", "compatible":
				f.Find("gate").Port = 2222
			case "preset", "address preset":
				f.Presets["vpn"] = config.Preset{Jump: "other"}
			case "unrelated":
				f.Find("other").Port = 2222
			default:
				f.Find("web1").Host = "192.0.2.4"
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if tc.allow {
				if m.conn == nil || m.conn.s == nil {
					t.Fatalf("blocked: %s", m.status)
				}
				return
			}
			if m.conn != nil || m.batch != nil || !m.isErr || !strings.Contains(m.status, strings.Fields(tc.line)[0]) || m.filter.Value() != tc.line {
				t.Fatalf("expected conflict on %q, status %q, filter %q", tc.line, m.status, m.filter.Value())
			}
		})
	}
}

func TestBlockedLineCannotReturn(t *testing.T) {
	for _, mode := range []string{"conflict", "read error", "invalid port"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			web := config.Host{Name: "web1", Host: "192.0.2.1"}
			f := &config.HostsFile{Hosts: []config.Host{web}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			f.Hosts[0].Host = "192.0.2.2"
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			if mode == "read error" {
				if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "invalid port" {
				m.Update(digitKey("/web1 -p x"))
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if !m.isErr || !strings.Contains(m.status, "port") {
					t.Fatalf("expected port error, got %q", m.status)
				}
				m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			}
			m.Update(digitKey("/web1 -p 2222"))
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !m.isErr || m.conn != nil {
				t.Fatal("blocked request reached SSH")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			m.restoreFilter()
			if m.typing || m.filter.Value() != "" {
				t.Fatal("old search restored after cancellation")
			}
		})
	}
}
