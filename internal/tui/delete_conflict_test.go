package tui

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func TestDeleteConfirmationConflict(t *testing.T) {
	for _, change := range []string{"address", "note", "defaults", "unrelated"} {
		for _, key := range []string{"ctrl+d", "dd"} {
			t.Run(key+"/"+change, func(t *testing.T) {
				setup(t, "lab")
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				h := config.Host{Name: "web", Host: "192.0.2.1"}
				must(app.AddHost("lab", h))
				must(history.Append("lab", history.Record{Host: h.Name, Op: "ssh"}))
				m := New(Options{Tenant: "lab"}).(*model)
				t.Cleanup(m.shutdown)
				if key == "dd" {
					m.Update(digitKey("d"))
					m.Update(digitKey("d"))
				} else {
					m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
				}
				if _, ok := m.ov.(*confirm); !ok {
					t.Fatal("expected confirmation")
				}
				newer := h
				switch change {
				case "address":
					newer.Host = "192.0.2.2"
					must(app.UpdateHost("lab", h, newer))
				case "note":
					newer.Note = "edited"
					must(app.UpdateHost("lab", h, newer))
				case "defaults":
					newer.Port = 2222
					must(app.SavePreset("lab", "", &config.Preset{Port: 2222}))
				case "unrelated":
					must(app.AddHost("lab", config.Host{Name: "db", Host: "192.0.2.2"}))
				}
				read := func(path string) []byte { b, err := os.ReadFile(path); must(err); return b }
				hosts, records := paths.HostsFile("lab"), paths.HistoryFile("lab")
				before, log := read(hosts), read(records)
				m.Update(digitKey("y"))
				if change == "unrelated" {
					f := hostsOf(t, "lab")
					if f.Find("web") != nil || f.Find("db") == nil || len(history.Read("lab")) != 0 {
						t.Error("failed to delete the confirmed host")
					}
					return
				}
				if !m.isErr || !strings.Contains(m.status, "changed") {
					t.Error("missing delete conflict")
				}
				if got := m.selected(); got == nil || got.Host.Host != newer.Host || got.Port != newer.Port || got.Note != newer.Note {
					t.Error("list not refreshed")
				}
				if !bytes.Equal(before, read(hosts)) || !bytes.Equal(log, read(records)) {
					t.Error("stale confirmation modified inventory or history")
				}
			})
		}
	}
}

func TestDeleteChangedOutsideFilter(t *testing.T) {
	for _, remove := range []bool{false, true} {
		setup(t, "lab")
		h := config.Host{Name: "node", Host: "192.0.2.1"}
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
		m := New(Options{Tenant: "lab"}).(*model)
		t.Cleanup(m.shutdown)
		m.showFilter(h.Host)
		m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
		newer := h
		newer.Host = "198.51.100.2"
		var err error
		if remove {
			err = app.RemoveHost("lab", h.Name)
		} else {
			err = app.UpdateHost("lab", h, newer)
		}
		if err != nil {
			t.Fatal(err)
		}
		m.Update(digitKey("y"))
		if remove {
			if !m.isErr || !strings.Contains(m.status, config.ErrNotFound.Error()) {
				t.Errorf("missing host: %q", m.status)
			}
		} else if got := m.selected(); got == nil || got.Host.Host != newer.Host {
			t.Error("updated row hidden by filter")
		}
	}
}
