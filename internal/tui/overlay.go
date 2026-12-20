package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// overlay is a modal window drawn instead of the host list.
type overlay interface {
	update(m *model, msg tea.Msg) tea.Cmd
	view(w, h int) []string
	hints() string
	title() string
}

// eachRune feeds a key of several runes (fast typing arrives as one key) to
// o rune by rune while o stays open; it reports false for any other key.
func eachRune(m *model, o overlay, k tea.KeyMsg) (tea.Cmd, bool) {
	if k.Type != tea.KeyRunes || len(k.Runes) < 2 || k.Paste {
		return nil, false
	}
	var cmds []tea.Cmd
	for _, r := range k.Runes {
		if m.ov != o {
			break
		}
		cmds = append(cmds, o.update(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt}))
	}
	return tea.Batch(cmds...), true
}

// applyMsg carries the result of background work back into Update.
type applyMsg func(m *model) tea.Cmd

type prompt struct {
	ttl, label, err string
	text            []string // shown above the input
	page, pages     int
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
	_ = in.Cursor.SetMode(cursor.CursorHide)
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
		case "ctrl+v":
			return m.pasteInto(&p.in)
		case "pgup":
			p.page = max(0, p.page-1)
			return nil
		case "pgdown":
			if p.page+1 < p.pages {
				p.page++
			}
			return nil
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
	label := ansi.Truncate(p.label, w-4-min(10, w/2), "…")
	setInputWidth(&p.in, w-ansi.StringWidth(label)-4)
	input := stMark.Render(label+": ") + inputView(p.in)
	tail := []string{input}
	if p.busy {
		tail = append(tail, "", stDim.Render("checking…"))
	} else if p.err != "" {
		tail = append(tail, "", stErr.Render(p.err))
	}
	if len(p.text) == 0 {
		return append([]string{""}, tail...)
	}
	if len(tail) > 1 && h-len(tail) < 2 {
		tail = []string{input, tail[len(tail)-1]}
	}
	lines := strings.Split(ansi.Hardwrap(strings.Join(p.text, "\n"), w, true), "\n")
	n := h - len(tail)
	if len(lines) > n {
		n = max(1, n-1)
		p.pages = (len(lines) + n - 1) / n
		p.page = min(p.page, p.pages-1)
		out := make([]string, n+1, n+1+len(tail))
		copy(out[:n], lines[p.page*n:])
		note := fmt.Sprintf("%d/%d pgup/pgdn", p.page+1, p.pages)
		out[n] = stDim.Render(ansi.Truncate(note, w, "…"))
		return append(out, tail...)
	}
	p.page, p.pages = 0, 1
	if len(lines)+2 <= n {
		lines = append(append([]string{""}, lines...), "")
	}
	return append(lines, tail...)
}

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
	switch qwerty(k).String() {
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

// menuItem is a line of a menu; one without run is a heading the cursor
// skips.
type menuItem struct {
	label string
	run   func(m *model) tea.Cmd
}

type menu struct {
	valid func() bool
	ttl   string
	items []menuItem
	cur   int
	top   int // first item shown when the items do not fit
}

func (u *menu) title() string { return u.ttl }
func (u *menu) hints() string { return "↑↓ j k choose · enter select · esc q close" }

func (u *menu) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if cmd, ok := eachRune(m, u, k); ok {
		return cmd
	}
	switch qwerty(k).String() {
	case "up", "k", "ctrl+k", "shift+tab":
		u.cur = u.next(u.cur, -1)
	case "down", "j", "ctrl+j", "tab":
		u.cur = u.next(u.cur, 1)
	case "home", "g":
		u.cur = u.next(-1, 1)
	case "end", "G":
		u.cur = u.next(len(u.items), -1)
	case "enter":
		if u.items[u.cur].run == nil {
			return nil
		}
		m.close(u)
		return u.items[u.cur].run(m)
	case "esc", "q", "ctrl+c", "ctrl+t", "ctrl+x":
		m.close(u)
	}
	return nil
}

// next is the first item from i in the direction d (1 or -1) that is not a
// heading, going round the ends; i itself when all others are headings.
func (u *menu) next(i, d int) int {
	n := len(u.items)
	for j := 1; j <= n; j++ {
		x := ((i+d*j)%n + n) % n
		if u.items[x].run != nil {
			return x
		}
	}
	return max(0, min(i, n-1))
}

func (u *menu) view(w, h int) []string {
	out := []string{""}
	n := max(1, h-1)
	u.top = max(0, min(u.top, u.cur, len(u.items)-n))
	if u.cur >= u.top+n {
		u.top = u.cur - n + 1
	}
	for i, it := range u.items {
		if i < u.top || i >= u.top+n {
			continue
		}
		if i == u.cur {
			out = append(out, stSel.Render(pad("▸ "+it.label, w)))
		} else {
			out = append(out, "  "+it.label)
		}
	}
	return out
}

type text struct {
	ttl   string
	lines []string
	top   int
	h     int // window height seen by the last view
}

func (t *text) title() string { return t.ttl }
func (t *text) hints() string { return "↑↓ j k · pgup pgdn ^u ^d · g G scroll · esc q close" }

// maxTop is the first line at which the last line is at the bottom.
func (t *text) maxTop() int { return max(0, len(t.lines)-t.h) }

func (t *text) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if cmd, ok := eachRune(m, t, k); ok {
		return cmd
	}
	page := max(1, t.h)
	switch qwerty(k).String() {
	case "up", "k", "ctrl+k":
		t.top = max(0, t.top-1)
	case "down", "j", "ctrl+j":
		t.top = min(t.maxTop(), t.top+1)
	case "pgup", "b", "ctrl+b":
		t.top = max(0, t.top-page)
	case "pgdown", " ", "f", "ctrl+f":
		t.top = min(t.maxTop(), t.top+page)
	case "ctrl+u":
		t.top = max(0, t.top-max(1, page/2))
	case "ctrl+d":
		t.top = min(t.maxTop(), t.top+max(1, page/2))
	case "home", "g":
		t.top = 0
	case "end", "G":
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
