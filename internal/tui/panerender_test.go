package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestRenderSplitStyles(t *testing.T) {
	defer func() { stBorder, stBorderOn, stBorderShare = borderStyles(profile) }()
	stBorder, stBorderOn, stBorderShare = borderStyles(colorprofile.ANSI256)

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
		end    = ansi.ResetStyle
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
	styleBefore := stReconnect
	t.Cleanup(func() { stReconnect = styleBefore })
	stReconnect = reconnectStyle(colorprofile.ANSI256)

	for _, tc := range []struct {
		name              string
		result            app.Result
		restored, missing bool
		want              string
	}{
		{"exit", app.Result{Authed: true, Code: 7, LastLine: "ignored"}, false, false, "exit 7"},
		{"missing", app.Result{}, true, true, "host not found"},
		{"restored", app.Result{}, true, false, "not connected"},
		{"lost", app.Result{Authed: true, Code: 255}, false, false, "connection lost"},
		{"early attach", app.Result{Code: 255, Reason: "Connection closed by 192.0.2.1 port 22"}, false, false, "server closed the connection"},
		{"early refusal", app.Result{Code: 255, Reason: "ssh: connect to host example.com port 22: Connection refused"}, false, false, "server refused the connection"},
		{"last line", app.Result{Code: 255, LastLine: "ssh: connect to host example.com port 22: Connection refused"}, false, false, "server refused the connection"},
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
			style := stSel.Background(lipgloss.Color("52"))
			status := style.Render(fmt.Sprintf("%-80s", msg))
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

func TestFailedReconnectStaysInPane(t *testing.T) {
	m, mk := guestModel(t)
	web, db := mk("web", m.tenant), mk("db", m.tenant)
	m.switchTab(m.tabIndex(web))
	p := web.focus
	p.done, p.s.Result.Code = true, 255
	m.setStatus("layout saved", false)
	m.batch = &batch{n: 1, redo: p}
	const reason = "server refused the connection"
	const raw = "ssh: connect to host web.example.com port 22: Connection refused"
	s := &app.Session{Host: "web", Result: app.Result{Host: "web", Code: 255, LastLine: raw}}
	m.Update(applyMsg(func(m *model) tea.Cmd {
		m.connStatus(s)
		return m.connEnded(&connecting{})
	}))
	checkStatus(t, m, "layout saved", false)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "web: "+reason+" · r reconnect · enter close") || strings.Count(view, reason) != 1 {
		t.Fatalf("retry failure outside pane or missing: %q", view)
	}
	for _, i := range []int{m.tabIndex(db), 0} {
		m.switchTab(i)
		if view := m.View().Content; strings.Contains(view, reason) || strings.Contains(view, "connection lost") {
			t.Fatalf("disconnect visible on tab %d: %q", i, view)
		}
	}
	m.connStatus(s)
	checkStatus(t, m, "web: "+raw, true)
}

func TestPaneFailureExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, mk := guestModel(t)
		web, db := mk("web", m.tenant).focus, mk("db", m.tenant).focus
		web.done, db.done = true, true
		original := web.showFailure("web: connection lost")
		other := db.showFailure("db: connection lost")
		time.Sleep(time.Second)
		start := time.Now()
		retry := web.showFailure("web: ssh: connect to host web.example.com port 22: Connection refused")
		run(m, original)
		run(m, other)
		if row := ansi.Strip(web.statusRow(54)); !strings.Contains(row, "refused the connection · r reconnect · enter close") || ansi.StringWidth(row) != 54 {
			t.Fatalf("retry lost its reason or keys: %q", row)
		}
		if row := strings.TrimSpace(ansi.Strip(db.statusRow(80))); row != "db · r reconnect · enter close" {
			t.Fatalf("expired disconnect: %q", row)
		}
		run(m, retry)
		if elapsed := time.Since(start); elapsed != 3500*time.Millisecond {
			t.Fatalf("retry message lasted %v", elapsed)
		}
		if row := strings.TrimSpace(ansi.Strip(web.statusRow(80))); row != "web · r reconnect · enter close" {
			t.Fatalf("expired retry: %q", row)
		}
	})
}

func TestReconnectRowColor(t *testing.T) {
	styleBefore := stReconnect
	t.Cleanup(func() { stReconnect = styleBefore })
	for _, tc := range []struct {
		profile colorprofile.Profile
		bg      string
	}{
		{colorprofile.TrueColor, "48;2;80;40;48"},
		{colorprofile.ANSI256, "48;5;52"},
		{colorprofile.ANSI, "41m"},
	} {
		stReconnect = reconnectStyle(tc.profile)
		synctest.Test(t, func(t *testing.T) {
			m, mk := guestModel(t)
			p := mk("web", m.tenant).focus
			p.s.Result.Code, p.done = 255, true
			check := func(w int, want string) {
				t.Helper()
				row := p.statusRow(w)
				if !strings.Contains(row, tc.bg) || ansi.StringWidth(row) != w || strings.TrimSpace(ansi.Strip(row)) != want {
					t.Fatalf("want background %s, text %q, got %q", tc.bg, want, row)
				}
			}
			check(80, "web: connection lost · r reconnect · enter close")
			for _, reason := range []string{"timeout", "web: ssh: connect to host web.example.com port 22: Connection timed out"} {
				expire := p.showFailure(reason)
				check(80, "web: connection timed out · r reconnect · enter close")
				check(26, "r reconnect · enter close")
				run(m, expire)
				check(80, "web · r reconnect · enter close")
			}
		})
	}
}

func TestPaneFailureReasons(t *testing.T) {
	p := mkPane("web", false, 255)
	defer p.scr.close()
	for input, want := range map[string]string{
		"web: ssh: connect to host web.example.com port 22: No route to host": "server unreachable",
		"ssh: Could not resolve hostname web.example.com: unknown host":       "could not resolve host name",
		"web: user@example.com: Permission denied (publickey).":               "SSH authentication failed",
		"Connection reset by 192.0.2.1 port 22":                               "server reset the connection",
		"broken pipe":                                                         "connection lost while sending data",
		"web (not saved): exit 255":                                           "connection lost",
		"web: \x1b[31mHost key\r\nverification failed.\x1b[m":                 "Host key verification failed.",
	} {
		if got := p.failureReason(input); got != want {
			t.Errorf("reason for %q: got %q, want %q", input, got, want)
		}
	}
}

func TestRestoreFailureStaysInPane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, mk := guestModel(t)
		p := mk("web", m.tenant).focus
		p.done = true
		p.s = app.Restored(app.Request{Target: "web"}, true)
		m.batch = &batch{keep: true, redo: p, what: "restored 1 tab", n: 1}
		m.failed("web: ssh: connect to host web.example.com port 22: Connection refused")
		expire := m.connEnded(&connecting{})
		checkStatus(t, m, "restored 1 tab · 0 of 1 panes connected", true)
		if row := ansi.Strip(p.statusRow(80)); !strings.Contains(row, "web: server refused the connection") {
			t.Fatalf("missing restore error: %q", row)
		}
		run(m, expire)
		if row := strings.TrimSpace(ansi.Strip(p.statusRow(80))); row != "web · r reconnect · enter close" {
			t.Fatalf("expired restore: %q", row)
		}
	})
}

func TestCloseFailedPaneDoesNotRepeatError(t *testing.T) {
	m, mk := guestModel(t)
	p := mk("web", m.tenant).focus
	p.s.Result = app.Result{Code: 255, LastLine: "Connection refused"}
	p.done = true
	p.showFailure(p.s.Result.LastLine)
	m.setStatus("layout saved", false)
	m.closePane(p)
	checkStatus(t, m, "layout saved", false)
}
