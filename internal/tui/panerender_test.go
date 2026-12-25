package tui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/malkafen/sx/internal/app"
)

func TestRenderSplitStyles(t *testing.T) {
	profile := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	lipgloss.SetColorProfile(termenv.ANSI256)

	m := &model{w: 7, h: 6}
	a, b, c, d := &pane{}, &pane{}, &pane{}, &pane{}
	tb := &tab{root: &node{p: a}, focus: a}
	tb.split(a, b, true)
	tb.split(a, c, false)
	tb.split(b, d, false)
	for p, label := range map[*pane]string{a: "A", b: "B", c: "C", d: "D"} {
		p.scr = newScreen(3, 2)
		t.Cleanup(p.scr.close)
		_, _ = p.scr.Write([]byte("\x1b[?25l" + label))
	}

	const (
		lit    = "\x1b[38;5;114m"
		plain  = "\x1b[38;5;240m"
		shared = "\x1b[38;5;167m"
		end    = "\x1b[0m"
	)
	want := []string{
		"A  " + lit + "│" + end + "B  ",
		"   " + lit + "│" + end + "   ",
		lit + "───┼" + end + plain + "───" + end,
		"C  " + plain + "│" + end + "D  ",
		"   " + plain + "│" + end + "   ",
	}
	if got := m.render(tb); !slices.Equal(got, want) {
		t.Errorf("focused: got %q, want %q", got, want)
	}
	m.shares = []*agentShare{{t: tb, p: b, ids: map[*pane]int{b: 1}}}
	want[0] = "A  " + shared + "│" + end + "B  "
	want[1] = "   " + shared + "│" + end + "   "
	want[2] = lit + "───" + end + shared + "┼───" + end
	if got := m.render(tb); !slices.Equal(got, want) {
		t.Errorf("shared: got %q, want %q", got, want)
	}
	tb.focus, tb.zoom = d, true
	d.scr.resize(7, 5)
	want = []string{"D      ", "       ", "       ", "       ", "       "}
	if got := m.render(tb); !slices.Equal(got, want) {
		t.Errorf("zoomed: got %q, want %q", got, want)
	}
}

func TestRenderFinishedPane(t *testing.T) {
	for _, tc := range []struct {
		name              string
		result            app.Result
		restored, missing bool
		want              string
	}{
		{"exit", app.Result{Authed: true, Code: 7, LastLine: "ignored"}, false, false, "exit 7"},
		{"missing", app.Result{}, true, true, "host not found"},
		{"restored", app.Result{}, true, false, "not connected"},
		{"lost", app.Result{Authed: true, Code: 255, Reason: "Broken pipe"}, false, false, "connection lost (broken pipe)"},
		{"last line", app.Result{Code: 255, LastLine: "Permission denied"}, false, false, "Permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mkPane("example.com", false, 0)
			t.Cleanup(p.scr.close)
			if tc.restored {
				p.s = app.Restored(app.Request{Target: "example.com"}, true)
			}
			p.s.Result, p.done, p.missing = tc.result, true, tc.missing
			tb := &tab{root: &node{p: p}, focus: p}
			m := &model{}
			p.scr.resize(80, 2)
			_, _ = p.scr.Write([]byte("output"))
			msg := " example.com: " + tc.want + " · r reconnect · enter close "
			status := stSel.Render(fmt.Sprintf("%-80s", msg))
			line := fmt.Sprintf("%-80s", "output")
			if got := m.renderPane(tb, p, 80, 2); !slices.Equal(got, []string{line, status}) {
				t.Errorf("two rows: %q, want output and %q", got, status)
			}
			p.scr.resize(80, 1)
			if got := m.renderPane(tb, p, 80, 1); !slices.Equal(got, []string{status}) {
				t.Errorf("one row: %q, want %q", got, status)
			}
			p.scr.setScroll(true)
			if got := m.renderPane(tb, p, 80, 1); !slices.Equal(got, []string{line}) {
				t.Errorf("scrolling: %q, want %q", got, line)
			}
		})
	}
}
