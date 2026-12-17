package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestHostColumnWidths(t *testing.T) {
	setup(t, "lab", "other")
	long := config.Host{Name: "frontend-application-001", Host: "界界.frontend.example.com", User: "deploy", Port: 2222}
	short := config.Host{Name: "db", Host: "192.0.2.1"}
	for _, h := range []config.Host{long, short} {
		if err := app.AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "lab"}).(*model)
	check := func(width, name, addr int) {
		t.Helper()
		sized(m, width, 20)
		header := strings.Split(ansi.Strip(m.View()), "\n")[3]
		want := fmt.Sprintf("%-*s  %-*s  GROUPS", name, "NAME", addr, "ADDRESS")
		if !strings.Contains(header, want) {
			t.Fatalf("width %d: %q, want %q", width, header, want)
		}
	}
	name, addr := len(long.Name), ansi.StringWidth(app.Addr(&long))
	check(70, 22, 22)
	check(130, name, addr)
	m.Update(digitKey("/db"))
	check(130, 8, 12)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	check(130, name, addr)
	if err := app.UpdateHost("lab", long.Name, config.Host{Name: "web", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	m.reload("web")
	check(130, 8, 12)
	if err := app.AddHost("other", long); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	check(130, name, addr)
}

func BenchmarkHostList(b *testing.B) {
	for _, n := range []int{50, 1000, 10000} {
		m := &model{w: 120, h: 30, tenant: "lab", filter: textinput.New()}
		m.filter.Prompt = "search: "
		for i := range n {
			name := fmt.Sprintf("web%05d", i)
			h := config.Host{Name: name, Host: name + ".example.com", User: "user", Port: 2222, Groups: []string{"prod", "frontend"}}
			m.all = append(m.all, app.HostView{Host: h})
		}
		m.apply()
		b.Run(fmt.Sprintf("Move/%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.cur = (m.cur + 1) % n
				m.View()
			}
		})
		b.Run(fmt.Sprintf("Filter/%d", n), func(b *testing.B) {
			m.filter.SetValue("web")
			b.ReportAllocs()
			for b.Loop() {
				m.apply()
			}
		})
	}
}
