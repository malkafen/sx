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

func TestListRejectsReassignedDestination(t *testing.T) {
	for _, mode := range []string{"row", "filter", "marked", "second mark", "click", "jump", "preset", "unrelated"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{
				Presets: map[string]config.Preset{"vpn": {Port: 2222, Jump: "gate"}},
				Hosts: []config.Host{
					{Name: "db", Host: "192.0.2.1", Preset: "vpn"},
					{Name: "gate", Host: "192.0.2.2"},
					{Name: "web", Host: "192.0.2.3"},
				},
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			switch mode {
			case "filter":
				m.Update(digitKey("/db"))
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			case "marked":
				m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			case "second mark":
				m.Update(digitKey("G "))
				m.Update(digitKey("g "))
			}
			switch mode {
			case "jump":
				f.Find("gate").Host = "192.0.2.4"
			case "preset":
				f.Presets["vpn"] = config.Preset{Port: 2223, Jump: "gate"}
			case "unrelated":
				f.Find("web").Host = "192.0.2.4"
			default:
				f.Find("db").Host = "192.0.2.4"
			}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			if mode == "click" {
				for range 2 {
					m.press(7, 4)
					m.release(7, 4)
				}
			} else {
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if mode == "unrelated" {
				if m.conn == nil || m.conn.s == nil || m.conn.s.Host != "db" {
					t.Fatalf("unrelated edit blocked db: %s", m.status)
				}
				return
			}
			if m.conn != nil || m.batch != nil || !m.isErr || !strings.Contains(m.status, "changed") {
				t.Fatalf("expected a conflict before any connection: %q", m.status)
			}
			if len(m.marked) > 0 || m.all[0].Host.Host != f.Find("db").Host || m.all[0].Port != f.Presets["vpn"].Port || m.all[1].Host.Host != f.Find("gate").Host {
				t.Fatal("did not refresh selection and routes")
			}
		})
	}
}

func TestMarkedBatchKeepsSelectedAddress(t *testing.T) {
	setup(t, "lab")
	const aliasProbe = `#!/bin/sh
case " $* " in *" -G "*) echo 'controlpath none'; exit 0 ;; esac
[ "$1" = -F ] && cat "$2"
`
	if err := os.WriteFile(app.SSHProg, []byte(aliasProbe), 0755); err != nil {
		t.Fatal(err)
	}
	web := config.Host{Name: "web", Host: "192.0.2.2"}
	for _, h := range []config.Host{{Name: "db", Host: "192.0.2.1"}, web} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.Update(digitKey("  "))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.conn == nil || m.batch == nil || len(m.batch.reqs) != 1 || m.batch.reqs[0].Target != "web" {
		t.Fatal("expected web to be queued after db")
	}
	next := web
	next.Host = "192.0.2.3"
	if err := app.UpdateHost("lab", web, next); err != nil {
		t.Fatal(err)
	}
	s, err := app.Prepare(m.batch.reqs[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := s.PreparedAddress(); got != app.Addr(&web) {
		t.Errorf("queued destination changed to %q", got)
	}
	var out, stderr bytes.Buffer
	if code, err := s.Run(t.Context(), nil, &out, &stderr, false); err != nil || code != 0 {
		t.Fatalf("alias probe: %d, %v, %s", code, err, stderr.String())
	}
	if !strings.Contains(out.String(), "HostName "+web.Host) || strings.Contains(out.String(), "HostName "+next.Host) {
		t.Error("queued login followed a changed alias")
	}
	retry, err := app.Prepare(s.Retry())
	if err != nil || retry.PreparedAddress() != app.Addr(&next) {
		t.Fatal("a new request reused the batch snapshot")
	}
}

func TestSelectionConflictRefresh(t *testing.T) {
	for _, mode := range []string{"insert before", "hidden reassigned", "hidden unchanged", "address filter"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{Hosts: []config.Host{
				{Name: "db", Host: "192.0.2.1"},
				{Name: "web", Host: "192.0.2.2"},
			}}
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			switch mode {
			case "insert before":
				f.Hosts = append(f.Hosts, config.Host{Name: "aaa", Host: "192.0.2.5"})
			case "address filter":
				m.showFilter("192.0.2.1")
			default:
				m.toggleMark("web")
				m.showFilter("db")
				if mode == "hidden reassigned" {
					f.Find("web").Host = "192.0.2.4"
				}
			}
			f.Find("db").Host = "192.0.2.3"
			if err := config.SaveHosts("lab", f); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				m.press(7, 4)
				m.release(7, 4)
			}
			if m.conn != nil || m.batch != nil || !m.isErr {
				t.Fatalf("expected a conflict, got %q", m.status)
			}
			if h := m.selected(); h == nil || h.Name != "db" || h.Host.Host != "192.0.2.3" {
				t.Fatal("refresh did not keep the changed host selected")
			}
			if m.isMarked("web") != (mode == "hidden unchanged") {
				t.Fatalf("marks after conflict: %q", m.marked)
			}
		})
	}
}

func TestSelectionRetryAfterReadError(t *testing.T) {
	for _, mode := range []string{"row", "marked", "click"} {
		t.Run(mode, func(t *testing.T) {
			setup(t, "lab")
			f := &config.HostsFile{Hosts: []config.Host{
				{Name: "db", Host: "192.0.2.1"},
				{Name: "web", Host: "192.0.2.2"},
			}}
			save := func() {
				t.Helper()
				if err := config.SaveHosts("lab", f); err != nil {
					t.Fatal(err)
				}
			}
			save()
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			if mode != "row" {
				m.toggleMark("web")
			}
			m.showFilter("db")
			m.search(false)
			open := func() {
				if mode != "click" {
					m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
					return
				}
				for range 2 {
					m.press(7, 4)
					m.release(7, 4)
				}
			}
			if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0600); err != nil {
				t.Fatal(err)
			}
			open()
			if m.conn != nil || m.batch != nil || !m.isErr || !strings.Contains(m.status, "hosts.yaml") {
				t.Fatalf("expected a read error before connecting, got %q", m.status)
			}
			if m.filter.Value() != "db" || m.selected() == nil || m.selected().Name != "db" ||
				len(m.all) != 2 || m.isMarked("web") != (mode != "row") {
				t.Fatal("read error lost the list, filter, selection or marks")
			}
			save()
			open()
			want := "db"
			if mode == "marked" {
				want = "web"
			}
			if m.conn == nil || m.conn.s == nil || m.conn.s.Host != want || m.isMarked("web") != (mode == "click") {
				t.Fatalf("retry did not open %q with the expected marks", want)
			}
		})
	}
}

func TestConflictUsesCheckedInventory(t *testing.T) {
	setup(t, "lab")
	f := &config.HostsFile{Hosts: []config.Host{
		{Name: "db", Host: "192.0.2.1"},
		{Name: "web", Host: "192.0.2.2"},
	}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.toggleMark("web")
	m.showFilter("db")
	f.Hosts[0].Host = "192.0.2.3"
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	reqs := []app.Request{{Tenant: "lab", Target: "db", SavedOnly: true}}
	changed, conflict := app.PinList(reqs, m.listCfg)
	if conflict == nil {
		t.Fatal("missing conflict")
	}
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.refreshSelection(changed, conflict)
	if h := m.selected(); h == nil || h.Host.Host != "192.0.2.3" || !m.isMarked("web") {
		t.Fatal("conflict refresh lost the checked list or hidden mark")
	}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	m.enter()
	if m.conn == nil || m.conn.s == nil || m.conn.s.Host != "web" {
		t.Fatal("retry did not open the unchanged mark")
	}
}
