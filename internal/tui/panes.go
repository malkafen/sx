package tui

import (
	"fmt"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

type pane struct {
	t           *tab
	s           *app.Session
	c           *connecting // source of the session events
	scr         *screen
	done        bool      // ssh exited; the pane waits for enter
	closing     bool      // closed by the user or on quit
	sync        bool      // receives the keys typed in any sync pane of its tab
	passthrough bool      // sends the prefix to this pane
	roams       bool      // has been a guest: its size may be another tab's
	missing     bool      // the saved host is gone, see hostGone
	text        []string  // a restored pane's saved lines, saved again as they are
	textAt      time.Time // when they were captured
	textShow    bool      // text not shown yet: written at the first relayout with the window's size
	failure     *paneFailure
	st          paneStats
	gone        chan struct{}
	shown       chan struct{} // its tab was shown (capacity 1)
}

type paneOutputMsg struct{ p *pane }

// Every paneOutputMsg draws the whole window, so output is taken in bursts:
// a shown pane's every outputDelay, a hidden tab's (its mark, its clipboard
// requests) every hiddenDelay or as soon as the tab is shown.
const (
	outputDelay = 10 * time.Millisecond
	hiddenDelay = 200 * time.Millisecond
)

func (p *pane) watch() tea.Cmd { return p.watchAfter(outputDelay) }

func (p *pane) watchAfter(d time.Duration) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-p.scr.changed:
		case <-p.gone:
			return nil
		}
		select {
		case <-time.After(d):
		case <-p.shown:
		case <-p.gone:
			return nil
		}
		return paneOutputMsg{p}
	}
}

func (p *pane) releaseScreen() {
	if p.gone != nil {
		select {
		case <-p.gone:
			return
		default:
			close(p.gone)
		}
	}
	if p.scr != nil {
		p.scr.close()
	}
}

func (p *pane) label() string { return p.s.Label() }

// ok: the session exited successfully (login succeeded, command exit 0).
func (p *pane) ok() bool { return p.s.Result.Authed && p.s.Result.Code == 0 }

// areas maps the visible panes of t to their areas below the tab bar.
func (m *model) areas(t *tab) map[*pane]rect {
	w, h := m.sessionSize()
	out := map[*pane]rect{}
	if t.zoom && t.focus != nil {
		out[t.focus] = rect{0, 0, w, h}
		return out
	}
	t.root.layout(rect{0, 0, w, h}, out, nil)
	return out
}

// scrollLabel is the indicator of a pane in scroll mode, empty otherwise.
func (p *pane) scrollLabel() string {
	pos := p.scr.scrollPos()
	if !pos.on {
		return ""
	}
	return fmt.Sprintf("scroll %d/%d · q quit · ↑↓ pgup pgdn", pos.offset, pos.total)
}

// scrollKey reports whether the key ended scroll mode.
func (p *pane) scrollKey(k tea.KeyPressMsg) bool {
	page := p.scr.scrollPos().page
	const all = 1 << 30
	switch k.String() {
	case "up", "k":
		p.scr.scrollBy(1)
	case "down", "j":
		p.scr.scrollBy(-1)
	case "pgup", "b", "ctrl+b":
		p.scr.scrollBy(page)
	case "pgdown", "f", "ctrl+f", "space":
		p.scr.scrollBy(-page)
	case "ctrl+u":
		p.scr.scrollBy(max(1, page/2))
	case "ctrl+d":
		p.scr.scrollBy(-max(1, page/2))
	case "g", "home":
		p.scr.scrollBy(all)
	case "G", "end":
		p.scr.scrollBy(-all)
	case "q", "esc", "enter", "ctrl+c":
		p.scr.setScroll(false)
		return true
	}
	return false
}

// scrollLine scrolls a pane a line into its history (up) or back, leaving
// the scroll mode at the bottom; a remote alternate screen does not scroll.
func (p *pane) scrollLine(up bool) {
	pos := p.scr.scrollPos()
	switch {
	case pos.on && up:
		p.scr.scrollBy(1)
	case pos.on && pos.offset <= 1:
		p.scr.setScroll(false)
	case pos.on:
		p.scr.scrollBy(-1)
	case up && pos.total > 0 && !p.scr.alt():
		p.scr.setScroll(true)
		p.scr.scrollBy(1)
	}
}

func (m *model) paneAt(t *tab, x, y int) *pane {
	for p, r := range m.areas(t) {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return p
		}
	}
	return nil
}

func (m *model) neighbour(t *tab, dir string) *pane {
	ar := m.areas(t)
	f, ok := ar[t.focus]
	if !ok {
		return nil
	}
	var best *pane
	bestD, bestO := math.MaxInt, -1
	for p, r := range ar {
		if p == t.focus {
			continue
		}
		d, o, ok := f.neighbourDistance(r, dir)
		if !ok {
			continue
		}
		if d < bestD || (d == bestD && (o > bestO || o == bestO && before(r, ar[best]))) {
			best, bestD, bestO = p, d, o
		}
	}
	return best
}

func (f rect) neighbourDistance(r rect, dir string) (d, o int, ok bool) {
	switch dir {
	case "left":
		d, o = f.x-(r.x+r.w), overlap(f.y, f.h, r.y, r.h)
	case "right":
		d, o = r.x-(f.x+f.w), overlap(f.y, f.h, r.y, r.h)
	case "up":
		d, o = f.y-(r.y+r.h), overlap(f.x, f.w, r.x, r.w)
	case "down":
		d, o = r.y-(f.y+f.h), overlap(f.x, f.w, r.x, r.w)
	}
	return d, o, d >= 0 && o > 0
}

// before: r is above s, or level with it and to the left.
func before(r, s rect) bool { return r.y < s.y || r.y == s.y && r.x < s.x }

func overlap(a, al, b, bl int) int { return min(a+al, b+bl) - max(a, b) }
