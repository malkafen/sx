package tui

import (
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	if cmd, handled := m.passthroughKey(k); handled {
		return cmd
	}
	if cmd, handled := m.resizeSequence(k); handled {
		return cmd
	}
	m.repeatTill = time.Time{}
	if m.prefix {
		return m.prefixedKey(k)
	}
	if keyName(k) == m.prefixKey().Key {
		m.pending = ""
		m.prefix = true
		return nil
	}
	if t := m.tab(); t != nil {
		return m.sessionKey(t, k)
	}
	return m.listKey(k)
}

func (m *model) passthroughKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	t := m.tab()
	if t == nil || t.focus == nil || !t.focus.passthrough || t.focus.done {
		return nil, false
	}
	m.prefix = false
	if k.String() == "f12" {
		t.focus.passthrough = false
		m.setStatus("passthrough off", false)
		return nil, true
	}
	return m.sessionKey(t, k), true
}

func (m *model) resizeSequence(k tea.KeyPressMsg) (tea.Cmd, bool) {
	rs, rest := resizes(qwerty(k))
	if rs == nil || (!m.prefix && !time.Now().Before(m.repeatTill)) {
		return nil, false
	}
	m.prefix = false
	m.resizeKey(m.tab(), rs)
	if rest == nil {
		return nil, true
	}
	m.repeatTill = time.Time{}
	return m.key(tea.KeyPressMsg{Text: string([]rune(k.Text)[utf8.RuneCountInString(k.Text)-len(rest):])}), true // as typed: it may be text
}

func (m *model) prefixedKey(k tea.KeyPressMsg) tea.Cmd {
	m.prefix = false
	if utf8.RuneCountInString(k.Text) > 1 {
		// typed quickly after the prefix: "bc" is the command b, then c
		r, n := utf8.DecodeRuneInString(k.Text)
		first := tea.KeyPressMsg{Code: r, Text: string(r), Mod: k.Mod}
		cmd := m.prefixCmd(qwerty(first))
		_, rest := m.update(tea.KeyPressMsg{Text: k.Text[n:], Mod: k.Mod})
		return tea.Batch(cmd, rest)
	}
	return m.prefixCmd(qwerty(k))
}

func (m *model) listKey(k tea.KeyPressMsg) tea.Cmd {
	if !m.typing && utf8.RuneCountInString(k.Text) > 1 {
		// fast typing arrives as one key: "/web" opens the search with "web"
		var cmds []tea.Cmd
		for _, r := range k.Text {
			_, cmd := m.update(tea.KeyPressMsg{Code: r, Text: string(r), Mod: k.Mod})
			cmds = append(cmds, cmd)
		}
		return tea.Batch(cmds...)
	}
	if m.typing {
		if cmd, done := m.searchKey(k); done {
			return cmd
		}
	} else {
		k = qwerty(k)
	}
	return m.listCommand(k)
}

func (m *model) listCommand(k tea.KeyPressMsg) tea.Cmd {
	h := m.selected()
	op := m.pending
	m.pending = ""
	key := k.String()
	if m.moveInList(key, h) {
		return nil
	}
	switch key {
	case "d", "y":
		m.listOperator(k, op, h)
	case "p":
		return m.paste()
	case "!":
		return m.openLocal()
	case "ctrl+q", "ctrl+c":
		return m.quit()
	case "/":
		m.search(true)
	case "esc":
		m.listEscape()
	case "tab", "shift+tab":
		m.cycleTenant(k)
	case "enter":
		return m.enter()
	default:
		return m.listAction(key, h)
	}
	return nil
}

func (m *model) moveInList(key string, h *app.HostView) bool {
	switch key {
	case "space":
		if h != nil {
			m.toggleMark(h.Name)
			m.cur = min(max(0, len(m.shown)-1), m.cur+1)
		}
	case "up", "k", "ctrl+k":
		m.cur = max(0, m.cur-1)
	case "down", "j", "ctrl+j":
		m.cur = min(max(0, len(m.shown)-1), m.cur+1)
	case "pgup", "left", "h":
		m.cur = max(0, m.cur-m.listHeight())
	case "pgdown", "right", "l":
		m.cur = max(0, min(len(m.shown)-1, m.cur+m.listHeight()))
	case "home", "g":
		m.cur = 0
	case "end", "G":
		m.cur = max(0, len(m.shown)-1)
	default:
		return false
	}
	return true
}

func (m *model) listOperator(k tea.KeyPressMsg, op string, h *app.HostView) {
	if op != k.String() {
		m.pending = k.String()
		return
	}
	if h == nil {
		return
	}
	if op == "y" {
		m.yank(h.Stored)
		m.setStatus("yanked "+h.Name+": p pastes a copy", false)
		return
	}
	m.ov = m.deleteConfirm(h, true)
}

func (m *model) listEscape() {
	switch {
	case m.filter.Value() != "":
		m.filter.SetValue("")
		m.apply()
	case len(m.marked) > 0:
		m.marked = nil
	case m.picking != nil:
		m.cancelPick()
	default:
		m.switchTab(m.lastSeenTab())
	}
}

func (m *model) cycleTenant(k tea.KeyPressMsg) {
	d := 1
	if k.String() == "shift+tab" {
		d = -1
	}
	if t := app.NextTenant(m.tenant, d); t != m.tenant && m.enterTenant(t) == nil {
		m.setStatus("tenant "+t, false)
	}
}

func (m *model) listAction(key string, h *app.HostView) tea.Cmd {
	switch key {
	case "ctrl+a":
		h, err := m.formSeed()
		if err != nil {
			m.setErr(err)
			return nil
		}
		m.ov = newHostForm("new host · "+m.tenant, m.tenant, "", h)
		return textinput.Blink
	case "ctrl+t":
		m.ov = m.tenantMenu()
		return nil
	case "ctrl+x":
		m.ov = m.toolsMenu()
		return nil
	case "?", "f1":
		m.ov = &text{ttl: "keys", lines: helpLines(false, m.prefixKey(), m.via)}
		return nil
	}
	return m.selectedHostAction(key, h)
}

func (m *model) selectedHostAction(key string, h *app.HostView) tea.Cmd {
	if h == nil {
		return nil
	}
	switch key {
	case "ctrl+e":
		return m.editHost(h.Name)
	case "ctrl+y":
		c := h.Stored
		c.Name = app.CopyName(m.tenant, h.Name)
		m.ov = newHostForm("copy of "+h.Name, m.tenant, "", c)
		return textinput.Blink
	case "ctrl+d":
		m.ov = m.deleteConfirm(h, false)
		return nil
	case "ctrl+p":
		return m.passwordMenu(h)
	}
	return nil
}

func (m *model) editHost(name string) tea.Cmd {
	cfg, err := config.LoadHosts(m.tenant)
	if err != nil {
		m.setErr(err)
		return nil
	}
	h := cfg.Find(name)
	if h == nil {
		m.reload("")
		m.setStatus("host "+name+" no longer exists", true)
		return nil
	}
	m.ov = hostFormWithConfig("edit "+name, m.tenant, name, *h, cfg)
	return textinput.Blink
}
