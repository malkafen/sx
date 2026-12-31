package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func (m *model) search(on bool) {
	m.typing = on
	styles := m.filter.Styles()
	styles.Focused.Prompt = stMark
	styles.Blurred.Prompt = stDim
	m.filter.SetStyles(styles)
	if on {
		m.filter.Placeholder = "filter, or user@host[:port] [-p -i -J] [+group]"
		m.filter.Focus()
		return
	}

	m.filter.Placeholder = "/ to filter or to type user@host"
	m.filter.Blur()
}

type completion struct {
	kind    string
	matches []string
	suffix  string
}

func completionWord(line string) (string, []string) {
	i := strings.LastIndexByte(line, ' ')
	if i <= 0 || i+1 == len(line) {
		return "", nil
	}
	word := line[i+1:]
	if (word[0] != '@' && word[0] != '+') || strings.Contains(line, " -- ") || app.ExactQuery(line) {
		return "", nil
	}
	fields := strings.Fields(line[:i])
	if len(fields) == 0 {
		return "", nil
	}
	return word, fields
}

func (m *model) searchCompletion() completion {
	if !m.typing {
		return completion{}
	}
	word, fields := completionWord(m.filter.Value())
	if word == "" {
		return completion{}
	}
	mark, prefix := word[:1], word[1:]
	kind, names := "preset", m.presets
	var parts app.LineParts
	if mark == "+" {
		kind, names = "group", m.groups
		if j := strings.LastIndexByte(word, ','); j >= 0 {
			fields = append(fields, word[:j])
			prefix = word[j+1:]
		}
		var r app.Request
		parts, _ = r.SplitLine(fields[1:])
	}
	c := completion{kind: kind}
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && !slices.Contains(parts.Groups, name) {
			if len(c.matches) == 0 {
				c.suffix = name[len(prefix):]
			}
			c.matches = append(c.matches, mark+name)
		}
	}
	return c
}

func (m *model) searchConnects() bool {
	q := strings.TrimSpace(m.filter.Value())
	return m.typing && len(m.marked) == 0 && q != "" && !app.ExactQuery(q) &&
		(len(m.shown) == 0 || strings.Contains(q, "@"))
}

// searchKey handles a key typed in the search line; done is false for the
// keys that work as in the list. Enter goes back to the list with the
// filter, or connects when the line is an address.
func (m *model) searchKey(k tea.KeyPressMsg) (cmd tea.Cmd, done bool) {
	if k.String() == "tab" {
		if c := m.searchCompletion(); c.kind != "" {
			if len(c.matches) == 0 {
				m.setStatus("no matching "+c.kind, true)
				return nil, true
			}
			m.filter.SetValue(m.filter.Value() + c.suffix + " ")
			m.filter.CursorEnd()
			m.apply()
			return nil, true
		}
	}
	switch k.String() {
	case "ctrl+v":
		return m.pasteInto(&m.filter), true
	case "enter":
		if m.searchConnects() {
			return m.enter(), true
		}
		m.search(false)
		return nil, true
	case "esc":
		m.filter.SetValue("")
		m.apply()
		m.search(false)
		return nil, true
	case "up", "down", "ctrl+k", "ctrl+j", "pgup", "pgdown", "tab", "shift+tab", "f1", "ctrl+q", "ctrl+c",
		"ctrl+a", "ctrl+e", "ctrl+y", "ctrl+d", "ctrl+p", "ctrl+t", "ctrl+x":
		return nil, false
	}
	return m.updateFilter(k), true
}

func (m *model) updateFilter(msg tea.Msg) tea.Cmd {
	old := m.filter.Value()
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	if m.filter.Value() != old {
		m.cur, m.top = 0, 0
		m.apply()
	}
	return cmd
}

func (m *model) formSeed() (config.Host, error) {
	q := strings.Fields(m.filter.Value())
	if len(q) == 0 || len(m.shown) > 0 || app.ExactQuery(m.filter.Value()) {
		return config.Host{}, nil
	}
	return app.DraftHost(m.tenant, q[0], q[1:])
}

// clearFilter empties the search line when a connection starts, so that the
// list and the picker open clean afterwards; the cursor stays on host.
func (m *model) clearFilter(host string) {
	m.filter.SetValue("")
	m.apply()
	m.search(false)
	for i, h := range m.shown {
		if h.Name == host {
			m.cur = i
		}
	}
}

// restoreFilter puts the address of a failed login back into the empty
// search line and opens it, so that a typo can be fixed.
func (m *model) restoreFilter() {
	q := m.retype
	m.retype = ""
	if q != "" && m.filter.Value() == "" && m.picking == nil {
		m.filter.SetValue(q)
		m.apply()
		m.search(true)
	}
}
