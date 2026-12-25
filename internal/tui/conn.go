package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

// ssh runs in the background on its own pty while the TUI shows progress
// and asks ssh's questions; only after a successful login the session gets
// its own tab.

type connEventMsg struct {
	c  *connecting
	ev app.Event
}

type connTickMsg struct{ c *connecting }

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type connecting struct {
	s       *app.Session // nil while the vault is being opened
	label   string
	since   time.Time
	frame   int
	notice  string
	aborted bool
	of      string          // "(2/5)" in a batch
	prefix  bool            // the prefix key was typed: drop the next key
	typed   []tea.KeyMsg    // typed ahead of the login event, replayed into the tab
	asked   map[string]bool // secret prompts asked so far: ssh asks again after a refusal
}

func (c *connecting) title() string { return "connecting" }
func (c *connecting) hints() string { return "esc cancel" }

func (c *connecting) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch k.String() {
	case "esc", "ctrl+c":
		c.abort()
	case m.prefixKey().Key:
		c.prefix = true // a tab command is not for the session
	default:
		if c.prefix {
			c.prefix = false
		} else if c.s != nil && len(c.typed) < 256 {
			c.typed = append(c.typed, k)
		}
	}
	return nil
}

func (c *connecting) abort() {
	c.aborted = true
	if c.s != nil {
		c.s.Cancel()
	}
}

func (c *connecting) view(w, h int) []string {
	state := "connecting to " + c.label + c.of
	if c.aborted {
		state = "cancelling " + c.label
	}
	out := []string{"", stMark.Render(spinner[c.frame%len(spinner)]) + " " + state + "… " + stDim.Render(fmt.Sprintf("%ds", int(time.Since(c.since).Seconds())))}
	if c.notice != "" {
		out = append(out, "", c.notice)
	}
	if c.s != nil {
		if l := c.s.Output(); l != "" {
			out = append(out, "", stDim.Render(l))
		}
	}
	return out
}

func (c *connecting) tick() tea.Cmd {
	c.frame++
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return connTickMsg{c} })
}

func (c *connecting) wait() tea.Cmd {
	s := c.s
	return func() tea.Msg { return connEventMsg{c, <-s.Events()} }
}

func (m *model) connect(r app.Request) tea.Cmd {
	s, err := app.Prepare(r)
	if err != nil {
		m.setErr(err)
		m.restoreFilter()
		return m.connEnded(&connecting{})
	}
	c := &connecting{label: s.Label(), since: time.Now(), of: m.batchLabel(), asked: map[string]bool{}}
	m.conn = c
	if !s.NeedsVault() {
		return m.startConn(c, s)
	}
	if m.master != "" {
		m.ov = c
	}
	return tea.Batch(c.tick(), m.askMaster("connect "+s.Label(), func(master string) error {
		pw, err := app.Passwords(r.Tenant, master, s.PasswordHosts())
		if err != nil {
			return err
		}
		return s.UsePasswords(pw)
	}, func(m *model, err error) tea.Cmd {
		if errors.Is(err, errCancelled) {
			c.aborted = true // esc at the master password stops a batch too
		}
		switch {
		case c.aborted:
			err = fmt.Errorf("cancelled")
		case err != nil:
		default:
			return m.startConn(c, s)
		}
		m.endConn(c)
		if c.aborted {
			m.setStatus("not connected: "+err.Error(), true)
		} else {
			m.failed("not connected: " + err.Error())
		}
		m.restoreFilter()
		return m.connEnded(c)
	}))
}

func (m *model) startConn(c *connecting, s *app.Session) tea.Cmd {
	m.ov = c
	w, h := m.sessionSize()
	if err := s.Start(h, w); err != nil {
		m.endConn(c)
		m.failed(c.label + ": ssh: " + err.Error())
		m.restoreFilter()
		return m.connEnded(c)
	}
	c.s = s
	c.since = time.Now()
	return tea.Batch(c.tick(), c.wait())
}

func (m *model) endConn(c *connecting) {
	if m.conn == c {
		m.conn = nil
		m.ov = nil
	}
}

func (m *model) connEvent(msg connEventMsg) tea.Cmd {
	c := msg.c
	if p := m.paneOf(c); p != nil {
		switch ev := msg.ev; {
		case ev.Exited:
			return m.paneExited(p)
		case ev.Prompt != nil:
			return tea.Batch(m.askSSH(c, ev.Prompt), c.wait())
		}
		return c.wait()
	}
	if m.conn != c {
		return nil
	}
	switch ev := msg.ev; {
	case ev.Authed:
		m.endConn(c)
		m.retype = ""
		m.setStatus("", false)
		unsaved := c.s.Host == ""
		name, err := c.s.SaveAddress()
		if unsaved && name == "" && c.s.Host != "" {
			m.reload(c.s.Host)
		}
		switch {
		case err != nil && !app.IsWarning(err):
			m.setStatus(err.Error(), true)
		case name != "":
			m.reload(name)
			m.setStatus(savedMsg(name, c.s.Result.JumpSaved), false)
			if err != nil {
				m.setStatus(m.status+"; "+err.Error(), true)
			}
		case len(c.s.Result.GroupsAdded) > 0:
			m.reload(c.s.Host)
			m.setStatus("added "+c.s.Host+" to groups "+strings.Join(c.s.Result.GroupsAdded, ", "), false)
		case c.s.Existing != "":
			m.setStatus(existingMsg(c.s.Existing), false)
		}
		return tea.Batch(m.openPane(c), c.wait(), m.connEnded(c))
	case ev.Exited:
		m.endConn(c)
		c.s.Finish()
		if t := c.s.Tenant(); t != m.tenant && (m.batch == nil || !m.batch.keep && m.batch.redo == nil) {
			m.enterTenant(t) // not for reconnects: a restore spans tenants, a pane stays in its tab
		}
		return tea.Batch(m.connDone(c.s), m.connEnded(c))
	case ev.Prompt != nil:
		return tea.Batch(m.askSSH(c, ev.Prompt), c.wait())
	}
	return c.wait()
}

type sshAsk struct {
	c *connecting
	p *app.Prompt
	o overlay
}

func (m *model) ask(c *connecting, p *app.Prompt, o overlay) {
	if !m.askShown() && (m.ov == nil || m.conn != nil && m.ov == m.conn) {
		m.ov = o
	}
	m.asks = append(m.asks, sshAsk{c, p, o})
}

func (m *model) askShown() bool {
	for _, a := range m.asks {
		if m.ov == a.o {
			return true
		}
	}
	return false
}

// showAsk refuses the questions of logins and panes that are gone and puts
// the first one left back on screen when another window replaced it and
// only the connecting window or nothing is shown now: ssh would wait for
// an answer forever.
func (m *model) showAsk() {
	live := m.asks[:0]
	removedShown := false
	for _, a := range m.asks {
		p := m.paneOf(a.c)
		if m.conn == a.c || p != nil && !p.done {
			live = append(live, a)
		} else {
			a.p.Refuse()
			if m.ov == a.o {
				m.ov = nil
				removedShown = true
			}
		}
	}
	clear(m.asks[len(live):])
	m.asks = live
	if len(m.asks) > 0 && !m.askShown() && (m.ov == nil || (m.conn != nil && m.ov == m.conn)) {
		m.ov = m.asks[0].o
	}
	if removedShown && m.ov == nil && m.conn != nil {
		m.ov = m.conn
	}
}

func (m *model) askSSH(c *connecting, p *app.Prompt) tea.Cmd {
	back := func(m *model, o overlay) {
		m.asks = slices.DeleteFunc(m.asks, func(a sshAsk) bool { return a.o == o })
		if len(m.asks) > 0 && m.ov == o {
			m.ov = m.asks[0].o
		} else if m.conn == c {
			m.ov = c
		} else {
			m.close(o)
		}
	}
	lines := textLines(p.Text)
	switch p.Kind {
	case app.PromptNotice:
		c.notice = p.Text
		if m.conn != c {
			m.setStatus(c.label+": "+p.Text, false)
		}
		return nil
	case app.PromptYesNo:
		// ssh accepts yes, no or the expected fingerprint: a visible input.
		pr := newPrompt("connecting to "+c.label, "yes / no / fingerprint", false)
		pr.text = lines
		pr.submit = func(m *model, v string) tea.Cmd {
			ans, ok := yesNo(v)
			if !ok {
				pr.err = fmt.Sprintf("%q: type yes, no or the fingerprint (SHA256:…)", v)
				return nil
			}
			p.Answer(ans)
			back(m, pr)
			return nil
		}
		pr.cancel = func(m *model) tea.Cmd {
			p.Answer("no")
			if m.conn == c {
				c.abort()
			}
			back(m, pr)
			return nil
		}
		m.ask(c, p, pr)
		return textinput.Blink
	case app.PromptConfirm:
		cf := &confirm{ttl: "connecting to " + c.label, text: lines}
		cf.yes = func(m *model) tea.Cmd { p.Answer(""); back(m, cf); return nil }
		cf.no = func(m *model) tea.Cmd {
			p.Refuse()
			if m.conn == c {
				c.abort()
			}
			back(m, cf)
			return nil
		}
		m.ask(c, p, cf)
		return nil
	}
	label := strings.TrimSuffix(strings.TrimSpace(lines[len(lines)-1]), ":")
	pr := newPrompt("connecting to "+c.label, label, true)
	if len(lines) > 1 {
		pr.text = lines[:len(lines)-1]
	}
	if c.asked[p.Text] {
		pr.err = "the previous answer was refused, try again"
	}
	c.asked[p.Text] = true
	pr.submit = func(m *model, v string) tea.Cmd {
		p.Answer(v)
		back(m, pr)
		return nil
	}
	pr.cancel = func(m *model) tea.Cmd {
		p.Refuse()
		if m.conn == c {
			c.abort()
		}
		back(m, pr)
		return nil
	}
	m.ask(c, p, pr)
	return textinput.Blink
}

// existingMsg is the status line when -n asked for a name but the address
// is already saved under another one.
func existingMsg(name string) string { return "already saved as " + name }

func savedMsg(name, jump string) string {
	msg := "saved as " + name
	if jump != "" {
		msg += ", jump as " + jump
	}
	return msg
}

// connDone offers to store a password typed by hand too. The host list
// stays in the current tenant: a session of another one may end in a tab
// not shown.
func (m *model) connDone(s *app.Session) tea.Cmd {
	r := s.Result
	t := s.Tenant()
	name := ""
	if h := m.selected(); h != nil && m.tab() == nil {
		name = h.Name
	} else if t == m.tenant {
		name = r.Host
	}
	m.reload(name)
	if !r.Authed {
		m.restoreFilter()
	}
	label := s.Label()
	switch {
	case r.Err != nil && !app.IsWarning(r.Err) && !r.Authed:
		m.failed(label + ": " + r.Err.Error())
	case r.Err != nil && !app.IsWarning(r.Err):
		m.setStatus(r.Err.Error(), true)
	case r.Cancelled && !r.Authed:
		m.setStatus(label+": cancelled", false)
	case !r.Authed:
		line := r.LastLine
		if line == "" {
			line = fmt.Sprintf("exit %d", r.Code)
		}
		if r.Host == "" {
			label += " (not saved)" // before the reason: a long line gets cut
		}
		m.failed(label + ": " + line)
	case r.Lost():
		m.setLost(label, r)
	case r.Saved:
		msg := savedMsg(r.Host, r.JumpSaved)
		if r.Code != 0 {
			msg += fmt.Sprintf("; exit %d", r.Code)
		}
		m.setStatus(msg, r.Code == 255)
	case r.Code != 0:
		m.setStatus(fmt.Sprintf("%s: exit %d", label, r.Code), r.Code == 255)
	case s.Existing != "":
		m.setStatus(existingMsg(s.Existing), false)
	case len(r.GroupsAdded) > 0:
		m.setStatus(label+" closed; added to groups "+strings.Join(r.GroupsAdded, ", "), false)
	default:
		m.setStatus(label+" closed", false)
	}
	if r.Err != nil && app.IsWarning(r.Err) {
		m.setStatus(m.status+"; "+r.Err.Error(), true)
	}
	if r.ManualPassword && r.Host != "" {
		host, typed := r.Host, r.Typed
		addr := passwordAddress(t, host)
		m.offers = append(m.offers, &confirm{ttl: "password",
			text: []string{
				fmt.Sprintf("You typed the password for %s by hand.", host),
				"Store it in the vault? [y/N]",
			},
			yes: func(m *model) tea.Cmd {
				if addr == "" || passwordAddress(t, host) != addr {
					m.setStatus(host+" changed: password not stored", true)
					return nil
				}
				if typed != "" {
					return m.storePassword(t, host, typed)
				}
				return m.askPassword(t, host)
			},
			no: func(m *model) tea.Cmd {
				m.setStatus("password not stored · ctrl+p stores it", false)
				return nil
			}})
	}
	return nil
}

func passwordAddress(tenant, name string) string {
	f, err := config.LoadHosts(tenant)
	if err == nil {
		if h := f.Find(name); h != nil {
			resolved := f.ResolveHost(*h)
			return app.Addr(&resolved)
		}
	}
	return ""
}

// yesNo normalises an answer to ssh's "(yes/no/[fingerprint])" question.
func yesNo(v string) (string, bool) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "y", "yes":
		return "yes", true
	case "n", "no":
		return "no", true
	}
	if strings.HasPrefix(v, "SHA256:") || strings.HasPrefix(v, "MD5:") {
		return v, true
	}
	return "", false
}
