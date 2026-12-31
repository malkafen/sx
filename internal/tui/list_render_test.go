package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestHostRowSelection(t *testing.T) {
	profile := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	lipgloss.SetColorProfile(termenv.ANSI256)
	m, mk := guestModel(t)
	mk("web", "app1")
	mk("db", "app1").focus.done = true
	mk("api", "app2")
	m.h = 14
	m.shown = []app.HostView{
		{Host: config.Host{Name: "web", Host: "192.0.2.1", Groups: []string{"a", "b"}}},
		{Host: config.Host{Name: "db", Host: "192.0.2.2"}},
		{Host: config.Host{Name: "api", Host: "192.0.2.3"}},
	}
	m.marked = []string{"web", "api"}
	web := fmt.Sprintf("%-8s  %-12s  %-20s ", "web", "192.0.2.1", "a,b")
	db := fmt.Sprintf("%-8s  %-12s  %-20s %8s", "db", "192.0.2.2", "", "")
	api := fmt.Sprintf("%-8s  %-12s  %-20s %8s", "api", "192.0.2.3", "", "")
	rows, first := m.appendHostRows([]string{"search"}, 55)
	want := []string{stSel.Render("● " + web + "    open"), "  " + db, stMark.Render("● ") + api, ""}
	if first != 2 || rows[0] != "search" || !slices.Equal(rows[first:], want) {
		t.Fatalf("rows %q, first %d, want %q", rows, first, want)
	}
	m.cur = 1
	rows, first = m.appendHostRows(nil, 55)
	want[0] = stMark.Render("● ") + web + stMark.Render("    open")
	want[1] = stSel.Render("▸ " + db)
	if first != 1 || !slices.Equal(rows[first:], want) {
		t.Fatalf("rows %q, first %d, want %q", rows, first, want)
	}
}

func TestHostRowWidths(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	m.h = 9
	long := config.Host{Name: "worker.example.com", Host: "2001:db8::1", User: "deploy", Port: 2222}
	m.all = []app.HostView{{Host: config.Host{Name: "cache", Host: "192.0.2.1"}}, {Host: long}}
	m.apply()
	rows, first := m.appendHostRows(nil, 30)
	if len(rows) != first+1 || m.nameMax != len(long.Name) || m.addrMax != len("deploy@[2001:db8::1]:2222") {
		t.Fatalf("rows %q, cached widths %d %d", rows, m.nameMax, m.addrMax)
	}
	m.cur = 1
	rows, first = m.appendHostRows(nil, 30)
	if m.top != 1 || !strings.Contains(ansi.Strip(rows[first]), "worker.ex…") {
		t.Fatalf("narrow row %q at %d", rows[first], m.top)
	}
	rows, first = m.appendHostRows(nil, 96)
	if !strings.Contains(ansi.Strip(rows[first]), "worker.example.com  deploy@[2001:db8::1]:2222") {
		t.Fatalf("wide row %q", rows[first])
	}
	m.filter.SetValue("cache")
	m.apply()
	rows, first = m.appendHostRows(nil, 96)
	widths := [2]int{m.nameMax, m.addrMax}
	if m.top != 0 || widths != [2]int{8, 12} || !strings.Contains(ansi.Strip(rows[first]), "cache") {
		t.Fatalf("after filtering: row %q at %d, widths %d %d", rows[first], m.top, m.nameMax, m.addrMax)
	}
}

func TestListViewCountsAndHints(t *testing.T) {
	m, mk := guestModel(t)
	m.w = 130
	m.all = []app.HostView{{Host: config.Host{Name: "web", Host: "192.0.2.1"}}}
	m.apply()
	if title := strings.Split(ansi.Strip(m.listView()), "\n")[0]; !strings.HasSuffix(title, "1 host ┐") {
		t.Fatalf("single host title %q", title)
	}
	m.pick(mk("work", m.tenant), true)
	m.marked = []string{"web"}
	m.filter.SetValue("new.example.com")
	m.apply()
	lines := strings.Split(ansi.Strip(m.listView()), "\n")
	if !strings.Contains(lines[0], "new pane in work") || !strings.HasSuffix(lines[0], "1 marked · 0/1 hosts ┐") {
		t.Fatalf("hidden mark title %q", lines[0])
	}
	if footer := lines[len(lines)-1]; !strings.Contains(footer, "enter open 1 in panes · space mark · esc clear filter") {
		t.Fatalf("marked picker footer %q", footer)
	}
	m.search(true)
	lines = strings.Split(ansi.Strip(m.listView()), "\n")
	if footer := lines[len(lines)-1]; !strings.Contains(footer, "enter back to the list · ↑↓ move · esc clear") {
		t.Fatalf("search footer %q", footer)
	}
}
