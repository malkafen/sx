package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// overlay is a modal window drawn instead of the host list.
type overlay interface {
	update(m *model, msg tea.Msg) tea.Cmd
	view(w, h int) []string
	hints() string
	title() string
}

// applyMsg carries the result of background work back into Update.
type applyMsg func(m *model) tea.Cmd

// --- prompt: one line of (secret) text ---

type prompt struct {
	ttl, label, err string
	text            []string // shown above the input
	in              textinput.Model
	busy            bool
	submit          func(m *model, v string) tea.Cmd
	cancel          func(m *model) tea.Cmd
}

func newPrompt(title, label string, secret bool) *prompt {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 1024
	if secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	in.Focus()
	_ = in.Cursor.SetMode(cursor.CursorStatic)
	return &prompt{ttl: title, label: label, in: in}
}

func (p *prompt) title() string { return p.ttl }
func (p *prompt) hints() string {
	if p.busy {
		return "working…"
	}
	return "enter ok · esc cancel"
}

func (p *prompt) update(m *model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		if p.busy {
			return nil
		}
		switch k.String() {
		case "enter":
			v := p.in.Value()
			p.in.SetValue("")
			return p.submit(m, v)
		case "esc", "ctrl+c":
			m.close(p)
			if p.cancel != nil {
				return p.cancel(m)
			}
			m.setStatus("cancelled", false)
			return nil
		}
	}
	var cmd tea.Cmd
	p.in, cmd = p.in.Update(msg)
	return cmd
}

func (p *prompt) view(w, h int) []string {
	p.in.Width = max(10, w-len(p.label)-6)
	out := []string{""}
	if len(p.text) > 0 {
		out = append(append(out, p.text...), "")
	}
	out = append(out, stMark.Render(p.label+": ")+p.in.View(), "")
	if p.busy {
		out = append(out, stDim.Render("checking…"))
	} else if p.err != "" {
		out = append(out, stErr.Render(p.err))
	}
	return out
}

// --- confirm: y/n question ---

type confirm struct {
	ttl  string
	text []string
	miss bool // a key other than y/n was pressed
	yes  func(m *model) tea.Cmd
	no   func(m *model) tea.Cmd
}

func (c *confirm) title() string { return c.ttl }
func (c *confirm) hints() string { return "y yes · n/esc no" }

func (c *confirm) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch k.String() {
	case "y", "Y":
		m.close(c)
		return c.yes(m)
	case "n", "N", "esc", "ctrl+c", "enter":
		m.close(c)
		if c.no != nil {
			return c.no(m)
		}
		m.setStatus("cancelled", false)
	default:
		c.miss = k.Type == tea.KeyRunes || k.Type == tea.KeySpace
	}
	return nil
}

func (c *confirm) view(w, h int) []string {
	out := append([]string{""}, c.text...)
	if c.miss {
		out = append(out, "", stErr.Render("press y for yes, n or esc for no"))
	}
	return out
}

// --- menu ---

type menuItem struct {
	label string
	run   func(m *model) tea.Cmd
}

type menu struct {
	ttl   string
	items []menuItem
	cur   int
}

func (u *menu) title() string { return u.ttl }
func (u *menu) hints() string { return "↑↓ choose · enter select · esc close" }

func (u *menu) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch k.String() {
	case "up", "ctrl+k", "shift+tab":
		u.cur = (u.cur + len(u.items) - 1) % len(u.items)
	case "down", "ctrl+j", "tab":
		u.cur = (u.cur + 1) % len(u.items)
	case "enter":
		m.close(u)
		return u.items[u.cur].run(m)
	case "esc", "ctrl+c", "ctrl+t", "ctrl+x":
		m.close(u)
	}
	return nil
}

func (u *menu) view(w, h int) []string {
	out := []string{""}
	for i, it := range u.items {
		if i == u.cur {
			out = append(out, stSel.Render(pad("▸ "+it.label, w)))
		} else {
			out = append(out, "  "+it.label)
		}
	}
	return out
}

// --- text: read-only scrollable text ---

type text struct {
	ttl   string
	lines []string
	top   int
	h     int // window height seen by the last view
}

func (t *text) title() string { return t.ttl }
func (t *text) hints() string { return "↑↓ pgup pgdn scroll · esc close" }

// maxTop is the first line at which the last line is at the bottom.
func (t *text) maxTop() int { return max(0, len(t.lines)-t.h) }

func (t *text) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	page := max(1, t.h)
	switch k.String() {
	case "up", "ctrl+k":
		t.top = max(0, t.top-1)
	case "down", "ctrl+j":
		t.top = min(t.maxTop(), t.top+1)
	case "pgup":
		t.top = max(0, t.top-page)
	case "pgdown", " ":
		t.top = min(t.maxTop(), t.top+page)
	case "home":
		t.top = 0
	case "end":
		t.top = t.maxTop()
	case "esc", "enter", "q", "?", "ctrl+c":
		m.close(t)
	}
	return nil
}

func (t *text) view(w, h int) []string {
	t.h = h
	t.top = min(t.top, t.maxTop())
	lines := t.lines[t.top:]
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func textLines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }
