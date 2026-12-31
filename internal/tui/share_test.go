package tui

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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

func TestShareDialogClosesWithPane(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	m.switchTab(1)
	m.tab().zoom = false
	p := m.tab().focus
	m.startShare(m.tab(), p)
	defer m.shareSrv.Close()
	if m.View().MouseMode != tea.MouseModeNone || !strings.Contains(m.View().Content, "curl -s") {
		t.Fatal("missing link")
	}
	p.done = true
	m.closePane(p)
	m.syncShares()
	if m.ov != nil || len(m.shares) != 0 || !strings.Contains(m.status, "agent access ended") {
		t.Fatalf("after exit: overlay %T, %d shares, status %q", m.ov, len(m.shares), m.status)
	}
	if strings.Contains(m.View().Content, "curl -s") {
		t.Fatal("closed link remains in the held frame")
	}
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("mouse reporting was not restored")
	}
}

func TestShareExitShowsQueuedOffer(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	m.shareMenu()
	defer m.shareSrv.Close()
	offer := &confirm{ttl: "password"}
	m.offers = []*confirm{offer}
	p := m.tab().focus
	p.done = true
	m.Update(applyMsg(func(m *model) tea.Cmd { return m.closePane(p) }))
	if m.ov != offer || len(m.offers) != 0 {
		t.Fatalf("after exit: overlay %T, %d pending offers", m.ov, len(m.offers))
	}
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
	_, _ = p4.scr.Write([]byte("\r\nfresh"))
	for _, path := range []string{"screen", "lines?from=0"} {
		get(t, a.sh.URL()+path, &scr)
		if got := strings.Join(scr.Lines, "|"); got != "$ uptime|up 3 days|"+share.HiddenLine+"|fresh" {
			t.Fatalf("%s after fresh output: %q", path, got)
		}
	}
	_, _ = p4.scr.Write([]byte("\x1b[H\x1b[2Jls\r\n")) // a cleared screen is served again
	get(t, a.sh.URL()+"screen", &scr)
	if got := strings.Join(scr.Lines, "|"); got != "ls" {
		t.Fatalf("new output after a pause: %s", got)
	}

	get(t, a.sh.URL()+"lines?from=0", &scr)
	if got := strings.Join(scr.Lines, "|"); strings.Contains(got, "secret") ||
		!strings.Contains(got, share.HiddenLine) || !strings.Contains(got, "ls") {
		t.Fatalf("history after clear: %q", got)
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

func TestShareInfoSmallHeightScroll(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	defer func() {
		if m.shareSrv != nil {
			m.shareSrv.Close()
		}
	}()
	m.startShare(m.tab(), m.tab().focus)
	info, ok := m.ov.(*shareInfo)
	if !ok {
		t.Fatalf("overlay %T", m.ov)
	}
	curl := info.a.sh.Curl()
	if len(curl) < 12 {
		t.Fatalf("curl too short: %q", curl)
	}
	view := strings.Join(info.view(40, 4), "\n")
	tail := curl[max(0, len(curl)-10):]
	if strings.Contains(view, tail) {
		t.Fatalf("small view unexpectedly contains tail %q:\n%s", tail, view)
	}
	info.update(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	view = strings.Join(info.view(40, 4), "\n")
	if !strings.Contains(view, tail) {
		t.Fatalf("paged view lacks curl tail %q:\n%s", tail, view)
	}
}

func TestSharedScreenPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name, before, paused, after, fresh string
		width, rows                        int
	}{
		{"wrap and scroll", "before\r\n", "private-one/private-two", "X\r\nFRESH\r\n", "FRESH", 12, 3},
		{"reset margins", "\x1b[2;4r\x1b[r\x1b[sbefore\r\n", "private", "\r\nFRESH\r\n", "FRESH", 30, 5},
		{"erase below", "before\r\n", "private", "\x1b[4;1HFRESH\x1b[J", "FRESH", 20, 5},
		{"erase above", "before\r\n", "private", "\x1b[4;1HFRESH\x1b[H\x1b[1J", "FRESH", 20, 5},
		{"changed row", "before", "\rprivate", "append\r\nFRESH", "FRESH", 20, 4},
		{"delete line", "before\r\n", "private", "\x1b[H\x1b[M\x1b[3;1HFRESH", "FRESH", 20, 4},
		{"regional scroll", "", "\x1b[2;4r\x1b[3;1Hprivate", "\x1b[4;1H\n\x1b[1;1HFRESH", "FRESH", 20, 5},
		{"alternate line feed", "\x1b[?1049h", "private", "\r\nFRESH\r\n", "FRESH", 30, 6},
		{"switch screens", "", "private", "\x1b[?1049hFRESH\x1b[?1049l\r\nFRESH", "FRESH", 20, 4},
		{"split UTF-8", "", "\xe3\x81", "\x82\r\nFRESH", "FRESH", 20, 4},
		{"repeat cell", "", "privateZ", "\r\n\x1b[6b\r\nFRESH", "FRESH", 20, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(tc.width, tc.rows)
			defer s.close()
			src := s.share(false)
			other := s.share(false)
			write := func(text string) {
				t.Helper()
				if _, err := s.Write([]byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			pause := func(on bool) {
				s.mu.Lock()
				defer s.mu.Unlock()
				src.pause(on)
			}
			write(tc.before)
			pause(true)
			write(tc.paused)
			pause(false)
			write(tc.after)
			got := strings.Join(src.Text(0).Lines, "|")
			for _, secret := range []string{"private", "part", "append", "あ", "ZZZZ"} {
				if strings.Contains(got, secret) {
					t.Fatalf("private output leaked in %q", got)
				}
			}
			if !strings.Contains(got, share.HiddenLine) || !strings.Contains(got, tc.fresh) {
				t.Fatalf("shared output: %q", got)
			}
			if tc.name == "changed row" && !strings.Contains(strings.Join(other.Text(0).Lines, "|"), "private") {
				t.Fatal("pause affected another share")
			}
			pause(true)
			write("\r\nsecret-again")
			pause(false)
			write("\x1b[H\x1b[2JPUBLIC")
			got = strings.Join(src.Text(0).Lines, "|")
			if strings.Contains(got, "secret-again") || !strings.Contains(got, "PUBLIC") {
				t.Fatalf("second pause: %q", got)
			}
			src.release()
			if len(src.Text(0).Lines) != 0 {
				t.Fatal("released source still readable")
			}
		})
	}
}

func TestSharedScreenPauseAfterAlternateResize(t *testing.T) {
	s := newScreen(10, 5)
	defer s.close()
	src := s.share(false)
	_, _ = s.Write([]byte("\x1b[5;1H\x1b[?1049h"))
	s.resize(6, 3)
	_, _ = s.Write([]byte("\x1b[?1049l"))
	s.mu.Lock()
	src.pause(true)
	s.mu.Unlock()
	_, _ = s.Write([]byte("ZZZZZZZZZZZZZ"))
	s.mu.Lock()
	src.pause(false)
	s.mu.Unlock()
	got := strings.Join(src.Text(0).Lines, "|")
	if strings.Contains(got, "Z") || !strings.Contains(got, share.HiddenLine) {
		t.Fatalf("shared output: %q", got)
	}
}

func TestSharedScreenKeepsGraphemes(t *testing.T) {
	text := strings.Repeat("x", 496) + "👩‍💻!"
	unshared := newScreen(80, 12)
	defer unshared.close()
	shared := newScreen(80, 12)
	defer shared.close()
	src := shared.share(false)
	_, _ = unshared.Write([]byte(text))
	_, _ = shared.Write([]byte(text))
	got, want := src.Text(0), unshared.Text(0)
	if strings.Join(got.Lines, "|") != strings.Join(want.Lines, "|") || got.CurX != want.CurX || got.CurY != want.CurY {
		t.Fatal("sharing changed grapheme rendering or the cursor")
	}
}

func TestSharePaneAddedWhilePaused(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
	}{
		{"main screen", "private", "\r\nfresh"},
		{"alternate screen", "private\x1b[?1049hprivate-alt", "\x1b[?1049l\r\nfresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(20, 5)
			defer s.close()
			_, _ = s.Write([]byte(tc.before))
			src := s.share(true)
			s.mu.Lock()
			src.pause(false)
			s.mu.Unlock()
			_, _ = s.Write([]byte(tc.after))
			got := strings.Join(src.Text(0).Lines, "|")
			if got != share.HiddenLine+"|fresh" {
				t.Fatalf("shared output: %q", got)
			}
		})
	}
}

func TestShareScopePaneExit(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	m.switchTab(1)
	web := m.tab()
	web.zoom = false
	m.shareMenu()
	if _, ok := m.ov.(*menu); !ok {
		t.Fatalf("expected scope menu, got %T", m.ov)
	}
	other := m.tabs[1].focus
	other.done = true
	m.closePane(other)
	m.Update(shareTickMsg{})
	if m.ov == nil {
		t.Fatal("unrelated tab closed the scope menu")
	}
	p := web.focus
	neighbor := web.own()[0]
	neighbor.done = true
	m.closePane(neighbor)
	m.Update(shareTickMsg{})
	if m.ov != nil || web.focus != p {
		t.Fatalf("after neighbor exit: overlay %T, focus changed %t", m.ov, web.focus != p)
	}
	m.shareMenu()
	if _, ok := m.ov.(*menu); !ok {
		t.Fatalf("expected refreshed scope menu, got %T", m.ov)
	}
	if !strings.Contains(m.View().Content, "all 2 panes") {
		t.Fatal("scope menu does not show the current pane count")
	}
	m.down = &point{3, 3}
	p.done = true
	m.closePane(p)
	m.Update(shareTickMsg{})
	if m.down != nil || strings.Contains(m.View().Content, "all 2 panes") {
		t.Fatal("stale scope menu or pending click")
	}
	if m.ov != nil || m.shareSrv != nil {
		t.Fatalf("after target exit: overlay %T, server started %t", m.ov, m.shareSrv != nil)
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
	if red := m.sharedArea(ar); !red(r.x+r.w, r.y) || red(r.x+r.w+3, r.y+r.h+50) {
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
