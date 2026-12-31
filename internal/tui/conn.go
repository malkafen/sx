package tui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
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
	ctx     context.Context
	stop    context.CancelFunc
	probe   sync.Mutex
	s       *app.Session // nil while the vault is being opened
	label   string
	since   time.Time
	frame   int
	notice  string
	aborted bool
	of      string          // "(2/5)" in a batch
	prefix  bool            // the prefix key was typed: drop the next key
	asked   map[string]bool // secret prompts asked so far: ssh asks again after a refusal

	typed      []tea.Msg // typed ahead of the login event, replayed into the tab
	typedBytes int
	typedErr   string
}

func (c *connecting) title() string { return "connecting" }
func (c *connecting) hints() string { return "esc cancel" }

func (c *connecting) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		if _, paste := msg.(tea.PasteMsg); !paste {
			return nil
		}
		if c.prefix && len(c.typed) > 0 {
			m.rejectLoginPaste(c)
		}
		if !c.typeAhead(msg) {
			c.typedErr = "pane input full, paste skipped"
			m.setStatus(c.typedErr, true)
		}
		return nil
	}
	switch keyName(k) {
	case "esc", "ctrl+c":
		m.abortLogin(c)
	case m.prefixKey().Key:
		c.prefix = true // a tab command is not for the session
	default:
		if !c.typeAhead(k) {
			c.typedErr = "pane input full, key skipped"
			m.setStatus(c.typedErr, true)
		}
	}
	return nil
}

// SSH can exit before the trailing Enter in this burst. Do not let
// that Enter open another session or reach a different pane.
func (m *model) abortLogin(c *connecting) {
	m.loginCancelUntil = time.Now().Add(20 * time.Millisecond)
	c.abort()
}

func (m *model) trailingEnter(msg tea.KeyPressMsg) bool {
	until := m.loginCancelUntil
	m.loginCancelUntil = time.Time{}
	return (msg.Code == tea.KeyEnter || msg.Code == tea.KeyKpEnter) && time.Now().Before(until)
}

// Match the server's paste budget and leave room in the pane queue for
// partial blocks, bracketed paste markers and individual key events.
const typeAheadLimit = 16 << 20

func (c *connecting) typeAhead(msg tea.Msg) bool {
	if c.prefix || c.s == nil || c.aborted {
		c.prefix = false
		return true
	}
	var size int
	switch k := msg.(type) {
	case tea.PasteMsg:
		size = len(k.Content)
	case tea.KeyPressMsg:
		size = len(k.Text)
	}
	if size > typeAheadLimit-c.typedBytes {
		return false
	}
	if !c.appendText(msg) {
		if len(c.typed) >= 256 {
			return false
		}
		c.typed = append(c.typed, msg)
	}
	c.typedBytes += size
	return true
}

func (c *connecting) clearTypeAhead() {
	c.typed, c.typedBytes, c.typedErr = nil, 0, ""
}

// Ultraviolet may split an ordinary line into one event per character.
// Keep the event limit for commands and bound the size of each text run.
func (c *connecting) appendText(msg tea.Msg) bool {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || k.Text == "" || k.Mod&^tea.ModShift != 0 || len(c.typed) == 0 {
		return false
	}
	last := len(c.typed) - 1
	prev, ok := c.typed[last].(tea.KeyPressMsg)
	if !ok || prev.Text == "" || prev.Mod&^tea.ModShift != 0 || len(prev.Text)+len(k.Text) > 256 {
		return false
	}
	prev.Text += k.Text
	c.typed[last] = prev
	return true
}

func (c *connecting) abort() {
	c.aborted = true
	c.clearTypeAhead()
	if c.stop != nil {
		c.stop()
	}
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
		if !m.retryError(err.Error()) {
			m.setErr(err)
		}
		m.restoreFilter()
		return m.connEnded(&connecting{})
	}
	c := &connecting{label: s.Label(), since: time.Now(), of: m.batchLabel(), asked: map[string]bool{}}
	parent := m.probes
	if parent == nil {
		parent = context.Background()
	}
	c.ctx, c.stop = context.WithCancel(parent)
	m.conn = c
	if !s.NeedsVault() {
		return m.startConn(c, s)
	}
	if m.master != "" {
		m.ov = c
	}
	return tea.Batch(c.tick(), m.askMaster("connect "+s.Label(), func(master string) error {
		pw, err := s.Passwords(parent, master)
		if err != nil {
			return err
		}
		c.probe.Lock()
		defer c.probe.Unlock()
		return s.UsePasswordsContext(c.ctx, pw)
	}, func(m *model, err error) tea.Cmd {
		return m.finishLoginUnlock(c, s, err)
	}))
}

func (m *model) finishLoginUnlock(c *connecting, s *app.Session, err error) tea.Cmd {
	if errors.Is(err, errCancelled) {
		m.abortLogin(c)
	}
	if c.aborted {
		err = fmt.Errorf("cancelled")
	} else if err == nil {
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
}

func (m *model) startConn(c *connecting, s *app.Session) tea.Cmd {
	m.ov = c
	w, h := m.sessionSize()
	if err := s.StartContext(c.ctx, h, w); err != nil {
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
	if c.stop != nil {
		c.stop()
	}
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
		m.setStatus(c.typedErr, c.typedErr != "")
		m.saveAtLogin(c.s)
		return tea.Batch(m.openPane(c), c.wait(), m.connEnded(c))
	case ev.Exited:
		return m.loginExited(c)
	case ev.Prompt != nil:
		return tea.Batch(m.askSSH(c, ev.Prompt), c.wait())
	}
	return c.wait()
}

func (m *model) loginExited(c *connecting) tea.Cmd {
	c.clearTypeAhead()
	m.endConn(c)
	c.s.Finish()
	if t := c.s.Tenant(); t != m.tenant && (m.batch == nil || !m.batch.keep && m.batch.redo == nil) {
		m.enterTenant(t) // not for reconnects: a restore spans tenants, a pane stays in its tab
	}
	return tea.Batch(m.connDone(c.s), m.connEnded(c))
}
