package tui

import (
	"fmt"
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
	sh      *share.Share
	t       *tab
	p       *pane // the shared pane; nil: every pane of t
	ids     map[*pane]int
	next    int
	paused  bool
	sources map[*pane]*sharedScreen
	last    []share.Pane
	was     string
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
	a := &agentShare{t: t, p: p, ids: map[*pane]int{}, sources: map[*pane]*sharedScreen{}}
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
	m.removeShare(a)
	m.setStatus("agent access ended: "+a.what()+why, false)
}

func (m *model) removeShare(a *agentShare) {
	m.shareSrv.Stop(a.sh)
	for _, src := range a.sources {
		src.release()
	}
	m.shares = slices.DeleteFunc(m.shares, func(x *agentShare) bool { return x == a })
}

func (m *model) pauseShare(a *agentShare, on bool) {
	if on == a.paused {
		return
	}
	for _, src := range a.sources {
		src.mu.Lock()
	}
	for _, src := range a.sources {
		src.pause(on)
	}
	a.paused = on
	a.sh.SetPaused(on)
	for _, src := range a.sources {
		src.mu.Unlock()
	}
	if on {
		m.setStatus("agent access paused: "+a.what(), false)
	} else {
		m.setStatus("agent access resumed: "+a.what(), false)
	}
}

// syncShares gives every share its panes as they are now and ends those
// whose pane or tab has closed.
func (m *model) syncShares() tea.Cmd {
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
				a.sources[p] = p.scr.share(a.paused)
			}
			out = append(out, share.Pane{ID: id, Host: p.label(), Tab: fmt.Sprintf("%d %s", a.t.num, a.t.name),
				State: paneState(p), Src: a.sources[p]})
		}
		for p := range a.ids {
			if !slices.Contains(ps, p) {
				delete(a.ids, p)
				a.sources[p].release()
				delete(a.sources, p)
			}
		}

		if w := a.what(); w != a.was || !samePanes(out, a.last) {
			a.sh.SetPanes(w, out)
			a.last, a.was = out, w
		}
	}
	if info, ok := m.ov.(*shareInfo); ok && !slices.Contains(m.shares, info.a) {
		m.close(info)
		m.hold = nil
		return tea.EnableMouseCellMotion
	}
	return nil
}

func samePanes(a, b []share.Pane) bool {
	return slices.EqualFunc(a, b, func(x, y share.Pane) bool {
		return x.ID == y.ID && x.Host == y.Host && x.Tab == y.Tab && x.State == y.State && x.Src == y.Src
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
			a.sources[old].release()
			delete(a.sources, old)
			a.sources[p] = p.scr.share(a.paused)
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
	panes, num := t.own(), t.num
	u := &menu{ttl: "share with an agent, read-only", valid: func() bool {
		return m.tab() == t && t.num == num && t.focus == p && slices.Equal(t.own(), panes)
	}}
	u.items = append(u.items, menuItem{"this pane: " + p.label(), func(m *model) tea.Cmd {
		return m.startShare(t, p)
	}}, menuItem{fmt.Sprintf("the tab %d %s: all %d panes", num, t.name, len(panes)),
		func(m *model) tea.Cmd {
			for _, a := range slices.Clone(m.shares) {
				if a.t == t {
					m.removeShare(a)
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
func (m *model) sharedArea(ar map[*pane]rect) func(x, y int) bool {
	var rs []rect
	for p, r := range ar {
		if m.shareOf(p) != nil {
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
type shareInfo struct {
	a   *agentShare
	top int
}

func (s *shareInfo) title() string { return "agent access" }
func (s *shareInfo) hints() string {
	return "↑↓ pgup pgdn scroll · enter copy · p pause · s stop · esc close"
}

// agentText is what the person gives the agent.
func (s *shareInfo) agentText() string {
	return "Read-only view of my terminal in sx (" + s.a.what() + "): I type, you watch. Start with:\n" + s.a.sh.Curl()
}

func (s *shareInfo) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch qwerty(k).String() {
	case "up", "k", "ctrl+k":
		s.top = max(0, s.top-1)
	case "down", "j", "ctrl+j":
		s.top++
	case "pgup":
		s.top = max(0, s.top-max(1, m.overlayHeight()))
	case "pgdown":
		s.top += max(1, m.overlayHeight())
	case "home", "g":
		s.top = 0
	case "end", "G":
		s.top = 1 << 30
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
	s.top = min(s.top, max(0, len(out)-h))
	for i, l := range out {
		out[i] = ansi.Truncate(l, w, "…")
	}
	return out[s.top:min(len(out), s.top+h)]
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

// lineCount is the number of the first screen row, see screen.
func (s *screen) lineCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.added
}

func (s *screen) text(from int, private map[int]bool) share.Text {
	t := share.Text{CurX: -1, CurY: -1, Seq: s.seq, Lines: []string{}}
	if s.closed {
		return t
	}
	t.Cols, t.Rows, t.Alt, t.Screen = s.vt.Width(), s.vt.Height(), s.vt.IsAltScreen(), s.added
	t.First = max(s.added-len(s.hist), min(from, s.added))
	for l := t.First; l < s.added; l++ {
		t.Lines = append(t.Lines, s.sharedLine(l, l, private))
	}
	var rows []string
	for y := range t.Rows {
		rows = append(rows, s.sharedLine(s.added+y, s.shareRow(y), private))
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

func (s *screen) Text(from int) share.Text {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text(from, nil)
}

func (s *screen) sharedLine(line, key int, private map[int]bool) string {
	text := plainLine(s.cells(line))
	if text != "" && private[key] {
		return share.HiddenLine
	}
	return text
}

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
