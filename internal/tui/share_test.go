package tui

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/share"
)

func TestScreenText(t *testing.T) {
	s := newScreen(10, 3)
	defer s.close()
	_, _ = s.Write([]byte("one\r\ntwo  \r\nthree\r\nfour\r\n"))
	seq, ch := s.Wait()
	tx := s.Text(0)
	if tx.First != 0 || tx.Screen != 2 || strings.Join(tx.Lines, "|") != "one|two|three|four" || tx.Cols != 10 || tx.Rows != 3 {
		t.Fatalf("text: %+v", tx)
	}
	if tx.CurX != 0 || tx.CurY != 2 {
		t.Fatalf("cursor %d,%d", tx.CurX, tx.CurY)
	}
	if tx = s.Text(1 << 30); tx.First != 2 || strings.Join(tx.Lines, "|") != "three|four" {
		t.Fatalf("screen only: %+v", tx)
	}
	_, _ = s.Write([]byte("\x1b[H\x1b[2Jвы 日本語\r\n"))
	if tx = s.Text(math.MaxInt); strings.Join(tx.Lines, "|") != "вы 日本語" {
		t.Fatalf("wide and cyrillic: %q", tx.Lines)
	}
	_, _ = s.Write([]byte("x"))
	select {
	case <-ch:
	default:
		t.Fatal("no wake on output")
	}
	if n, _ := s.Wait(); n == seq {
		t.Fatal("seq kept")
	}
	s.close()
	if tx := s.Text(0); len(tx.Lines) != 0 {
		t.Fatalf("closed: %+v", tx)
	}
	if _, ch := s.Wait(); ch != nil {
		t.Fatal("closed screen wakes waiters")
	}
}

func get(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if v != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	return resp.StatusCode
}

func TestShare(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	defer func() {
		if m.shareSrv != nil {
			m.shareSrv.Close()
		}
	}()
	m.w, m.h = 200, 30
	db := m.tab()
	p4 := db.focus
	_, _ = p4.scr.Write([]byte("$ uptime\r\nup 3 days"))

	m.prefixCmd(digitKey("A")) // one pane: straight to the share
	info, ok := m.ov.(*shareInfo)
	if !ok || len(m.shares) != 1 {
		t.Fatalf("no share: %+v", m.ov)
	}
	a := m.shares[0]
	view := strings.Join(info.view(120, 20), "\n")
	if !strings.Contains(view, a.sh.Curl()) || !strings.Contains(view, "ssh -R ") {
		t.Fatalf("info: %s", view)
	}
	copied := stubCopy(t)
	runAll(m, info.update(m, digitKey("c")))
	if m.ov != nil || *copied != info.agentText() || !strings.Contains(*copied, a.sh.URL()) || m.status != "copied: give it to the agent" {
		t.Fatalf("copy: %q, status %q", *copied, m.status)
	}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "◉ AI") || !strings.Contains(bar, "◉ 3 ⇣db") {
		t.Fatalf("bar: %s", bar)
	}

	var scr struct {
		Host  string
		Lines []string
	}
	if code := get(t, a.sh.URL()+"screen", &scr); code != 200 || scr.Host != "db1" || strings.Join(scr.Lines, "|") != "$ uptime|up 3 days" {
		t.Fatalf("screen: %d %+v", code, scr)
	}
	if !strings.Contains(ansi.Strip(m.shareMark()), "reading") {
		t.Fatalf("mark: %q", ansi.Strip(m.shareMark()))
	}

	// a pause hides what it let onto the screen, not what was there before
	m.pauseShare(a, true)
	if code := get(t, a.sh.URL()+"screen", nil); code != 423 {
		t.Fatalf("paused: %d", code)
	}
	_, _ = p4.scr.Write([]byte("\r\nsecret"))
	m.pauseShare(a, false)
	get(t, a.sh.URL()+"screen", &scr)
	if got := strings.Join(scr.Lines, "|"); got != "$ uptime|up 3 days|"+share.HiddenLine {
		t.Fatalf("after pause: %q", got)
	}
	_, _ = p4.scr.Write([]byte("x")) // typed into the hidden row: still hidden
	get(t, a.sh.URL()+"screen", &scr)
	if got := strings.Join(scr.Lines, "|"); strings.Contains(got, "secret") || !strings.Contains(got, share.HiddenLine) {
		t.Fatalf("secret after resume: %q", got)
	}
	_, _ = p4.scr.Write([]byte("\x1b[H\x1b[2Jls\r\n")) // a cleared screen is served again
	get(t, a.sh.URL()+"screen", &scr)
	if got := strings.Join(scr.Lines, "|"); got != "ls" {
		t.Fatalf("new output after a pause: %s", got)
	}

	// a reconnect keeps the pane shared
	p5 := prepared(t, p4.s.Retry())
	m.replacePane(p4, db.root, p5)
	m.syncShares()
	if a.p != p5 || a.ids[p5] != 1 || len(m.shares) != 1 {
		t.Fatalf("reconnect: %+v", a)
	}

	// closing the pane ends the share and its token
	url := a.sh.URL()
	p5.done = true
	m.closePane(p5)
	m.syncShares()
	if len(m.shares) != 0 || !strings.Contains(m.status, "agent access ended") {
		t.Fatalf("after close: %d shares, %q", len(m.shares), m.status)
	}
	if _, err := http.Get(url); err == nil {
		t.Fatal("still served")
	}
}

func TestShareTab(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	defer func() {
		if m.shareSrv != nil {
			m.shareSrv.Close()
		}
	}()
	m.switchTab(1)
	web := m.tab()
	web.zoom = false
	m.prefixCmd(digitKey("A"))
	u := m.ov.(*menu)
	if len(u.items) != 2 || u.items[1].label != "the tab 1 web: all 3 panes" {
		t.Fatalf("menu: %+v", u.items)
	}
	u.items[1].run(m)
	a := m.shares[0]
	if a.p != nil || len(a.ids) != 3 {
		t.Fatalf("tab share: %+v", a)
	}
	var ps struct {
		Panes []struct {
			Pane int
			Host string
		}
	}
	get(t, a.sh.URL()+"panes", &ps)
	if len(ps.Panes) != 3 || ps.Panes[0].Host != "web1" || ps.Panes[2].Pane != 3 {
		t.Fatalf("panes: %+v", ps)
	}
	if code := get(t, a.sh.URL()+"screen", nil); code != 400 {
		t.Fatalf("screen without pane=: %d", code)
	}
	// the borders of a shared tab are red, whichever pane has the focus
	ar := m.areas(web)
	r := ar[web.root.panes()[0]]
	if red := m.sharedArea(web, ar); !red(r.x+r.w, r.y) || red(r.x+r.w+3, r.y+r.h+50) {
		t.Fatalf("red borders around %+v", r)
	}

	// a pane split in later joins the share with a new id
	p := prepared(t, a.t.root.panes()[0].s.Retry())
	web.split(web.focus, p, true)
	m.syncShares()
	if a.ids[p] != 4 {
		t.Fatalf("new pane id %d", a.ids[p])
	}

	// A on a shared pane shows its window, where s stops it
	m.ov = nil
	m.prefixCmd(digitKey("A"))
	info, ok := m.ov.(*shareInfo)
	if !ok {
		t.Fatalf("no window: %+v", m.ov)
	}
	info.update(m, digitKey("p")) // paused
	if !a.paused || !strings.Contains(strings.Join(info.view(100, 20), "\n"), "paused") {
		t.Fatalf("not paused")
	}
	info.update(m, digitKey("p")) // resumed
	m.prefixCmd(digitKey("A"))
	runAll(m, info.update(m, digitKey("s"))) // stopped
	if len(m.shares) != 0 || m.shareMark() != "" {
		t.Fatal("not stopped")
	}
}
