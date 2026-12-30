package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

type sshAsk struct {
	c *connecting
	p *app.Prompt
	o overlay
}

func (m *model) ask(c *connecting, p *app.Prompt, o overlay) {
	if m.canShowAsk() {
		m.ov = o
	}
	m.asks = append(m.asks, sshAsk{c, p, o})
}

func (m *model) canShowAsk() bool {
	for _, a := range m.asks {
		if m.ov == a.o {
			return false
		}
	}
	return m.ov == nil || m.conn != nil && m.ov == m.conn
}

// Another window can displace a question while ssh still waits for its answer.
func (m *model) showAsk() {
	removedShown := m.pruneAsks()
	if len(m.asks) > 0 && m.canShowAsk() {
		m.ov = m.asks[0].o
	}
	if removedShown && m.ov == nil && m.conn != nil {
		m.ov = m.conn
	}
}

func (m *model) pruneAsks() (removedShown bool) {
	live := m.asks[:0]
	for _, a := range m.asks {
		p := m.paneOf(a.c)
		if m.conn == a.c || p != nil && !p.done {
			live = append(live, a)
			continue
		}
		a.p.Refuse()
		if m.ov == a.o {
			m.ov = nil
			removedShown = true
		}
	}
	clear(m.asks[len(live):])
	m.asks = live
	return removedShown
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
