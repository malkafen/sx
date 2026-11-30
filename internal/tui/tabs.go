package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

// Tabs: the host list is tab 0; every logged-in ssh session gets its own
// tab with a virtual terminal. Keys go to the session of the active tab,
// except after the prefix ctrl+\ which starts a tab command.

const prefixKey = "ctrl+\\"

type tab struct {
	name     string
	s        *app.Session
	c        *connecting // source of the session events
	scr      *screen
	done     bool // ssh exited; the tab waits for enter
	closing  bool // closed by the user or on quit
	activity bool // output while the tab was not shown
	gone     chan struct{}
}

type tabOutputMsg struct{ t *tab }

// watch waits for output of the tab's session.
func (t *tab) watch() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-t.scr.changed:
		case <-t.gone:
			return nil
		}
		time.Sleep(10 * time.Millisecond) // draw bursts of output at once
		return tabOutputMsg{t}
	}
}

// tab returns the active session tab, nil for the host list.
func (m *model) tab() *tab {
	if m.active > 0 && m.active <= len(m.tabs) {
		return m.tabs[m.active-1]
	}
	return nil
}

func (m *model) tabIndex(t *tab) int {
	for i, x := range m.tabs {
		if x == t {
			return i + 1
		}
	}
	return -1
}

func (m *model) tabOf(c *connecting) *tab {
	for _, t := range m.tabs {
		if t.c == c {
			return t
		}
	}
	return nil
}

// switchTab makes tab i (0 = host list) active.
func (m *model) switchTab(i int) {
	if i < 0 || i > len(m.tabs) || i == m.active {
		return
	}
	m.last, m.active = m.active, i
	if t := m.tab(); t != nil {
		t.activity = false
	}
}

// sessionSize is the terminal size of a session: the whole screen below
// the tab bar.
func (m *model) sessionSize() (w, h int) { return m.w, max(1, m.h-1) }

// openTab shows a logged-in session in a new active tab.
func (m *model) openTab(c *connecting) tea.Cmd {
	w, h := m.sessionSize()
	t := &tab{name: c.s.Label(), s: c.s, c: c, scr: newScreen(w, h), gone: make(chan struct{})}
	t.scr.connect(c.s.Attach(t.scr))
	for _, k := range c.typed {
		t.scr.key(k)
	}
	m.tabs = append(m.tabs, t)
	m.switchTab(len(m.tabs))
	return t.watch()
}

// tabOutput marks activity and keeps watching.
func (m *model) tabOutput(t *tab) tea.Cmd {
	i := m.tabIndex(t)
	if i < 0 {
		return nil
	}
	if i != m.active {
		t.activity = true
	}
	return t.watch()
}

// tabExited handles the end of a session shown in a tab: a normal end of an
// interactive session closes the tab, otherwise the output stays until enter.
func (m *model) tabExited(t *tab) tea.Cmd {
	t.done = true
	r := t.s.Finish()
	if t.closing || (r.Authed && !t.s.HasCommand()) {
		return m.closeTab(t)
	}
	return nil
}

// closeTab removes a tab whose ssh has exited and reports the result.
func (m *model) closeTab(t *tab) tea.Cmd {
	i := m.tabIndex(t)
	if i < 0 {
		return nil
	}
	m.tabs = append(m.tabs[:i-1], m.tabs[i:]...)
	close(t.gone)
	t.scr.close()
	switch {
	case m.active == i:
		m.active = 0
	case m.active > i:
		m.active--
	}
	if m.last >= i {
		m.last = max(0, m.last-1)
	}
	cmd := m.connDone(t.s)
	if t.closing {
		m.setStatus("closed "+t.name, false)
	}
	return cmd
}

// endTab asks ssh of a tab to exit; the tab closes when it has.
func (m *model) endTab(t *tab) tea.Cmd {
	t.closing = true
	if t.done {
		return m.closeTab(t)
	}
	t.s.Close()
	return nil
}

// liveTabs counts tabs with a running ssh.
func (m *model) liveTabs() int {
	n := 0
	for _, t := range m.tabs {
		if !t.done {
			n++
		}
	}
	return n
}

// quit leaves sx; open sessions are closed after a confirmation.
func (m *model) quit() tea.Cmd {
	n := m.liveTabs()
	if n == 0 {
		return tea.Quit
	}
	s := "s are"
	if n == 1 {
		s = " is"
	}
	m.ov = &confirm{ttl: "quit", text: []string{fmt.Sprintf("%d ssh session%s open. Close and quit? [y/N]", n, s)},
		yes: func(m *model) tea.Cmd {
			for _, t := range m.tabs {
				t.closing = true
				if !t.done {
					t.s.Close()
				}
			}
			return tea.Quit
		}}
	return nil
}

// shutdown ends all sessions after the program has stopped, so that new
// addresses are still saved and history is written.
func (m *model) shutdown() {
	for _, t := range m.tabs {
		t.s.Close()
	}
	deadline := time.After(3 * time.Second)
	for _, t := range m.tabs {
		res := make(chan struct{})
		go func() { t.s.Finish(); close(res) }()
		select {
		case <-res:
		case <-deadline:
			return
		}
	}
}

// sessionKey sends a key to the session of tab t.
func (m *model) sessionKey(t *tab, k tea.KeyMsg) tea.Cmd {
	if !t.done {
		t.scr.key(k)
		return nil
	}
	switch k.String() {
	case "enter", "esc", "q", " ":
		return m.closeTab(t)
	}
	return nil
}

// prefixCmd runs the tab command after the prefix key.
func (m *model) prefixCmd(k tea.KeyMsg) tea.Cmd {
	t := m.tab()
	switch s := k.String(); s {
	case prefixKey:
		if t != nil && !t.done {
			t.scr.send("\x1c")
		}
	case "c", "0":
		m.switchTab(0)
		if len(m.tabs) > 0 {
			m.setStatus("enter opens the host in a new tab", false)
		}
	case "n", "right", "tab":
		m.switchTab((m.active + 1) % (len(m.tabs) + 1))
	case "p", "left", "shift+tab":
		m.switchTab((m.active + len(m.tabs)) % (len(m.tabs) + 1))
	case "l":
		m.switchTab(m.last)
	case ",":
		if t == nil {
			m.setStatus("the host list cannot be renamed", true)
			return nil
		}
		return m.renameTab(t)
	case "x", "&":
		if t == nil {
			return nil
		}
		if t.done {
			return m.closeTab(t)
		}
		m.ov = &confirm{ttl: "close tab", text: []string{fmt.Sprintf("Close tab %s and its ssh session? [y/N]", t.name)},
			yes: func(m *model) tea.Cmd { return m.endTab(t) }}
	case "w":
		m.ov = m.tabMenu()
	case "?":
		m.ov = &text{ttl: "keys", lines: textLines(helpText)}
	case "esc", "ctrl+c":
	default:
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(m.tabs) {
			m.switchTab(n)
			return nil
		}
		m.setStatus("unknown tab command ^\\ "+s+" (^\\ ? for keys)", true)
	}
	return nil
}

func (m *model) renameTab(t *tab) tea.Cmd {
	p := newPrompt("rename tab", "name", false)
	p.in.SetValue(t.name)
	p.in.CursorEnd()
	p.submit = func(m *model, v string) tea.Cmd {
		m.close(p)
		if v = strings.TrimSpace(v); v == "" {
			v = t.s.Label()
		}
		t.name = v
		m.setStatus("tab renamed to "+v, false)
		return nil
	}
	m.ov = p
	return textinput.Blink
}

func (m *model) tabMenu() overlay {
	u := &menu{ttl: "tabs", cur: m.active}
	u.items = append(u.items, menuItem{"0 hosts", func(m *model) tea.Cmd { m.switchTab(0); return nil }})
	for i, t := range m.tabs {
		i, label := i+1, fmt.Sprintf("%d %s", i+1, t.name)
		if t.done {
			label += " (exited)"
		}
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd { m.switchTab(i); return nil }})
	}
	return u
}

// tabBar is the top line when sessions are open.
func (m *model) tabBar() string {
	sep := stBar.Foreground(lipgloss.Color("240")).Render("│")
	parts := []string{tabLabel("0", "hosts", m.active == 0, false, false)}
	for i, t := range m.tabs {
		parts = append(parts, tabLabel(strconv.Itoa(i+1), t.name, m.active == i+1, t.done, t.activity))
	}
	left := strings.Join(parts, sep)
	var right string
	switch {
	case m.prefix:
		right = stTabOn.Render(" ^\\ ") + stBar.Render(" tab command… ")
	case m.status != "" && m.active > 0:
		st := stBar.Foreground(lipgloss.Color("150"))
		if m.isErr {
			st = st.Foreground(lipgloss.Color("210"))
		}
		right = st.Render(m.status + " ")
	default:
		right = stBar.Foreground(lipgloss.Color("245")).Render("^\\ ? keys ")
	}
	right = ansi.Truncate(right, max(0, m.w/2), "…")
	left = ansi.Truncate(left, max(0, m.w-lipgloss.Width(right)), "…")
	gap := stBar.Render(strings.Repeat(" ", max(0, m.w-lipgloss.Width(left)-lipgloss.Width(right))))
	return left + gap + right
}

func tabLabel(n, name string, active, done, activity bool) string {
	s := " " + n + " " + name
	if done {
		s += " ✗"
	} else if activity {
		s += " •"
	}
	s += " "
	switch {
	case active:
		return stTabOn.Render(s)
	case done:
		return stBar.Foreground(lipgloss.Color("243")).Render(s)
	case activity:
		return stBar.Bold(true).Foreground(lipgloss.Color("179")).Render(s)
	}
	return stBar.Render(s)
}

// sessionView draws the active session below the tab bar.
func (m *model) sessionView(t *tab) []string {
	lines := t.scr.lines(!t.done && !m.prefix)
	if t.done {
		r := t.s.Result
		msg := fmt.Sprintf(" %s: exit %d · press Enter to close the tab ", t.name, r.Code)
		if !r.Authed && r.LastLine != "" {
			msg = fmt.Sprintf(" %s: %s · press Enter to close the tab ", t.name, r.LastLine)
		}
		lines[len(lines)-1] = stSel.Render(pad(msg, m.w))
	}
	return lines
}
