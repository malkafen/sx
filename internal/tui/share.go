package tui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/share"
)

// Agent access: prefix A shares the focused pane or its whole tab with an
// AI agent, read-only, through internal/share. While anything is shared the
// tab bar shows a red block, the shared tab's label is red and so are the
// borders of shared panes.

var (
	cBarRed       = lipgloss.CompleteColor{TrueColor: "#d75f5f", ANSI256: "167", ANSI: "1"}
	stShare       = stBlock(cBarRed)
	stShareText   = stBar.Bold(true).Foreground(cBarRed)
	stBorderShare = lipgloss.NewStyle().Foreground(cBarRed)
)

// readLit is how long the mark says "reading" after a request of the agent.
const readLit = 2 * time.Second

type agentShare struct {
	sh     *share.Share
	t      *tab
	p      *pane // the shared pane; nil: every pane of t
	ids    map[*pane]int
	next   int
	paused bool
	pauses map[*pane][]share.Pause
	snap   map[*pane]pauseSnap // while paused: what the screen held then
	last   []share.Pane        // as last given to sh
	was    string              // what() then
}

// pauseSnap is the screen of a pane when its share was paused.
type pauseSnap struct {
	from  int // the first screen row
	rows  int
	clear uint64
	text  map[int]string // line number -> text, empty lines included
}

func (a *agentShare) what() string {
	tb := fmt.Sprintf("tab %d %s", a.t.num, a.t.name)
	if a.p != nil {
		return a.t.tenant + ": pane " + a.p.label() + " in " + tb
	}
	return a.t.tenant + ": " + tb
}

type shareReadMsg struct{}

type shareTickMsg struct{}

func (m *model) watchReads() tea.Cmd {
	reads := m.shareSrv.Reads()
	return func() tea.Msg {
		<-reads
		return shareReadMsg{}
	}
}

// startShare shares pane p of t, or the whole tab t for a nil p, and shows
// the link for the agent.
func (m *model) startShare(t *tab, p *pane) tea.Cmd {
	var cmd tea.Cmd
	if m.shareSrv == nil {
		m.shareSrv = share.NewServer()
		cmd = m.watchReads()
	}
	a := &agentShare{t: t, p: p, ids: map[*pane]int{}, pauses: map[*pane][]share.Pause{}, snap: map[*pane]pauseSnap{}}
	sh, err := m.shareSrv.Start(config.ShareListen(), a.what())
	if err != nil {
		m.setStatus(err.Error(), true)
		return cmd
	}
	a.sh = sh
	m.shares = append(m.shares, a)
	m.syncShares()
	m.ov = &shareInfo{a: a}
	return tea.Batch(cmd, tea.DisableMouse)
}

func (m *model) stopShare(a *agentShare, why string) {
	m.shareSrv.Stop(a.sh)
	m.shares = slices.DeleteFunc(m.shares, func(x *agentShare) bool { return x == a })
	m.setStatus("agent access ended: "+a.what()+why, false)
}

func (m *model) pauseShare(a *agentShare, on bool) {
	if on == a.paused {
		return
	}
	for p := range a.ids {
		if on {
			a.snap[p] = snapshot(p.scr)
		} else if sn, ok := a.snap[p]; ok {
			tx := p.scr.Text(math.MaxInt)
			a.pauses[p] = append(a.pauses[p], share.Pause{From: sn.from, To: tx.Screen, Rows: sn.rows,
				Before: sn.text, Clear: tx.Clear})
			delete(a.snap, p)
		}
	}
	a.paused, a.last = on, nil
	m.syncShares()
	a.sh.SetPaused(on)
	if on {
		m.setStatus("agent access paused: "+a.what(), false)
	} else {
		m.setStatus("agent access resumed: "+a.what(), false)
	}
}

// syncShares gives every share its panes as they are now and ends those
// whose pane or tab has closed.
func (m *model) syncShares() {
	for _, a := range slices.Clone(m.shares) {
		var ps []*pane
		switch {
		case m.tabIndex(a.t) < 0 || a.t.root == nil:
		case a.p == nil:
			ps = a.t.own()
		case a.t.root.find(a.p) != nil:
			ps = []*pane{a.p}
		}
		if len(ps) == 0 {
			m.stopShare(a, " (closed)")
			continue
		}
		out := make([]share.Pane, 0, len(ps))
		for _, p := range ps {
			id, ok := a.ids[p]
			if !ok {
				a.next++
				id = a.next
				a.ids[p] = id
				if a.paused {
					// the pane arrived during the pause: its screen is
					// what the pause let in
					tx := p.scr.Text(math.MaxInt)
					a.snap[p] = pauseSnap{from: tx.Screen, rows: tx.Rows, clear: tx.Clear}
				}
			}
			out = append(out, share.Pane{ID: id, Host: p.label(), Tab: fmt.Sprintf("%d %s", a.t.num, a.t.name),
				State: paneState(p), Src: p.scr, Pauses: slices.Clone(a.pauses[p])})
		}
		for p := range a.ids {
			if !slices.Contains(ps, p) {
				delete(a.ids, p)
				delete(a.pauses, p)
				delete(a.snap, p)
			}
		}
		if w := a.what(); w != a.was || !samePanes(out, a.last) {
			a.sh.SetPanes(w, out)
			a.last, a.was = out, w
		}
	}
}

func samePanes(a, b []share.Pane) bool {
	return slices.EqualFunc(a, b, func(x, y share.Pane) bool {
		return x.ID == y.ID && x.Host == y.Host && x.Tab == y.Tab && x.State == y.State && x.Src == y.Src &&
			len(x.Pauses) == len(y.Pauses)
	})
}

// shareReplace keeps a reconnected pane shared under its id.
func (m *model) shareReplace(old, p *pane) {
	for _, a := range m.shares {
		if a.p == old {
			a.p = p
		}
		if id, ok := a.ids[old]; ok {
			a.ids[p] = id
			delete(a.ids, old)
			delete(a.pauses, old)
			delete(a.snap, old)
			if a.paused {
				tx := p.scr.Text(math.MaxInt)
				a.snap[p] = pauseSnap{from: tx.Screen, rows: tx.Rows, clear: tx.Clear}
			}
		}
	}
}

func paneState(p *pane) string {
	switch {
	case !p.done:
		return "live"
	case p.s.Restored():
		return "not connected"
	}
	return "exited"
}

func (m *model) shareOf(p *pane) *agentShare {
	for _, a := range m.shares {
		if _, ok := a.ids[p]; ok {
			return a
		}
	}
	return nil
}

func (m *model) tabShared(t *tab) bool {
	return slices.ContainsFunc(m.shares, func(a *agentShare) bool { return a.t == t })
}

// shareMenu is prefix A: the window of the share this pane belongs to, or
// the choice of what to share.
func (m *model) shareMenu() tea.Cmd {
	t := m.tab()
	if t == nil || t.focus == nil {
		m.setSlip("agent access: open a host first")
		return nil
	}
	if a := m.shareOf(t.focus); a != nil {
		m.ov = &shareInfo{a: a}
		return tea.DisableMouse // the link is to be selected and copied
	}
	p := t.focus
	switch {
	case t.isGuest(p):
		return m.startShare(p.t, p)
	case len(t.own()) == 1:
		return m.startShare(t, p)
	}
	u := &menu{ttl: "share with an agent, read-only"}
	u.items = append(u.items, menuItem{"this pane: " + p.label(), func(m *model) tea.Cmd {
		return m.startShare(t, p)
	}}, menuItem{fmt.Sprintf("the tab %d %s: all %d panes", t.num, t.name, len(t.own())),
		func(m *model) tea.Cmd {
			for _, a := range slices.Clone(m.shares) {
				if a.t == t {
					m.shareSrv.Stop(a.sh)
					m.shares = slices.DeleteFunc(m.shares, func(x *agentShare) bool { return x == a })
				}
			}
			return m.startShare(t, nil)
		}})
	m.ov = u
	return nil
}

// shareMark is the red block of the tab bar while anything is shared.
func (m *model) shareMark() string {
	if len(m.shares) == 0 {
		return ""
	}
	s := " ◉ AI"
	if n := len(m.shares); n > 1 {
		s += " " + strconv.Itoa(n)
	}
	paused, reading := true, false
	for _, a := range m.shares {
		paused = paused && a.paused
		reading = reading || time.Since(a.sh.LastRead()) < readLit
	}
	switch {
	case paused:
		s += " paused"
	case reading:
		s += " reading"
	}
	return stShare.Render(s + " ")
}

// shareLabel marks the label of a shared tab.
func shareLabel(label string, active bool) string {
	s := " ◉" + ansi.Strip(label)
	if active {
		return stShare.Render(s)
	}
	return stShareText.Render(s)
}

// sharedArea tells whether border cell x, y touches a shared pane.
func (m *model) sharedArea(t *tab, ar map[*pane]rect) func(x, y int) bool {
	var rs []rect
	for p, r := range ar {
		if a := m.shareOf(p); a != nil && (a.t == t || a.p == p) {
			rs = append(rs, r)
		}
	}
	return func(x, y int) bool {
		for _, r := range rs {
			if x >= r.x-1 && x <= r.x+r.w && y >= r.y-1 && y <= r.y+r.h {
				return true
			}
		}
		return false
	}
}

// shareInfo shows how to hand a share to the agent.
type shareInfo struct{ a *agentShare }

func (s *shareInfo) title() string { return "agent access" }
func (s *shareInfo) hints() string { return "enter copy · p pause · s stop · esc close" }

// agentText is what the person gives the agent.
func (s *shareInfo) agentText() string {
	return "Read-only access to my terminal in sx (" + s.a.what() + "): I run the commands, you see the screen. Start with:\n" + s.a.sh.Curl()
}

func (s *shareInfo) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch qwerty(k).String() {
	case "enter", "c", "y":
		m.close(s)
		if !slices.Contains(m.shares, s.a) {
			return tea.EnableMouseCellMotion
		}
		at, text := clipSeq.Add(1), s.agentText()
		cp := func() tea.Msg {
			ok, err := copyNewer(at, text)
			return applyMsg(func(m *model) tea.Cmd {
				switch {
				case err != nil:
					m.setStatus("copy failed: "+err.Error(), true)
				case ok:
					m.setStatus("copied: give it to the agent", false)
				}
				return nil
			})
		}
		return tea.Batch(cp, tea.EnableMouseCellMotion)
	case "p":
		m.pauseShare(s.a, !s.a.paused)
	case "s":
		m.close(s)
		m.stopShare(s.a, "")
		return tea.EnableMouseCellMotion
	case "esc", "q", "ctrl+c":
		m.close(s)
		return tea.EnableMouseCellMotion
	}
	return nil
}

func (s *shareInfo) view(w, h int) []string {
	a := s.a
	state := ""
	if a.paused {
		state = stErr.Render("  paused")
	}
	out := []string{
		"",
		stShareText.UnsetBackground().Render("◉ ") + a.what() + state,
		"",
	}
	for _, l := range wrap(a.sh.Curl(), w-4) {
		out = append(out, "  "+stKey.Render(l))
	}
	out = append(out, "")
	port := strconv.Itoa(a.sh.Port())
	if !a.sh.Loopback() {
		out = append(out, "  HTTPS, key pinned · anyone with the link reads these panes")
	}
	out = append(out,
		"  other machines  "+stKey.Render("ssh -R "+port+":127.0.0.1:"+port+" host"),
		"  or reach it directly with "+stKey.Render("share_listen 0.0.0.0:7777")+
			stDim.Render(" in config.yaml"))
	for i, l := range out {
		out[i] = ansi.Truncate(l, w, "…")
	}
	return out
}

// wrap cuts s into lines of at most w cells.
func wrap(s string, w int) []string {
	w = max(10, w)
	var out []string
	for len(s) > w {
		out = append(out, s[:w])
		s = s[w:]
	}
	return append(out, s)
}

// snapshot is the text of the lines on the screen of s now.
func snapshot(s *screen) pauseSnap {
	tx := s.Text(math.MaxInt)
	sn := pauseSnap{from: tx.Screen, rows: tx.Rows, clear: tx.Clear, text: make(map[int]string, len(tx.Lines))}
	for i, l := range tx.Lines {
		sn.text[tx.First+i] = l
	}
	return sn
}

// lineCount is the number of the first screen row, see screen.
func (s *screen) lineCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.added
}

// Text implements share.Source: plain text from line from on.
func (s *screen) Text(from int) share.Text {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := share.Text{CurX: -1, CurY: -1, Seq: s.seq, Clear: s.clear, Lines: []string{}}
	if s.closed {
		return t
	}
	t.Cols, t.Rows, t.Alt, t.Screen = s.vt.Width(), s.vt.Height(), s.vt.IsAltScreen(), s.added
	t.First = max(s.added-len(s.hist), min(from, s.added))
	for l := t.First; l < s.added; l++ {
		t.Lines = append(t.Lines, plainLine(s.cells(l)))
	}
	var rows []string
	for y := range t.Rows {
		rows = append(rows, plainLine(s.cells(s.added+y)))
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	t.Lines = append(t.Lines, rows...)
	if !s.vt.CursorHidden() {
		pos := s.vt.CursorPosition()
		t.CurX, t.CurY = pos.X, pos.Y
	}
	return t
}

// Wait implements share.Source.
func (s *screen) Wait() (uint64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.seq, nil
	}
	if s.wake == nil {
		s.wake = make(chan struct{})
	}
	return s.seq, s.wake
}

// plainLine is the text of a line without colours or trailing blanks.
func plainLine(line uv.Line) string {
	var b strings.Builder
	for x := range line {
		c := line[x]
		switch {
		case cont(line, x):
		case c.Content == "":
			b.WriteByte(' ')
		default:
			safeCell(&c)
			b.WriteString(c.Content)
		}
	}
	return strings.TrimRight(b.String(), " ")
}
