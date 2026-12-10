package tui

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/malkafen/sx/internal/server"
)

// requestMsg is a request of an sx command line (sx pane) through the server.
type requestMsg struct {
	id string
	r  server.Request
}

// answer handles a request and writes the reply to the server.
func (m *model) answer(msg requestMsg) tea.Cmd {
	var rep server.Reply
	switch msg.r.Op {
	case "panes":
		rep.Panes = m.paneList(msg.r.Tenant)
	case "capture", "send":
		p, sp, err := m.findPane(msg.r.Pane, msg.r.Tenant)
		switch {
		case err != nil:
			rep.Error = err.Error()
		case msg.r.Op == "capture":
			rep.Panes, rep.Lines = []server.Pane{sp}, p.scr.plain(msg.r.Lines)
		case p.done:
			rep.Error = fmt.Sprintf("pane %s (%s) is %s", sp.ID, sp.Host, sp.State)
		default:
			keys, err := keyInput(msg.r.Keys)
			if err != nil {
				rep.Error = err.Error()
				break
			}
			p.scr.sendInput(msg.r.Text, keys)
			rep.Panes = []server.Pane{sp}
			m.setStatus("sx pane send → "+sp.ID+" "+sp.Host, false)
		}
	default:
		rep.Error = fmt.Sprintf("unknown request %q: the running sx is older than this one", msg.r.Op)
	}
	js, err := json.Marshal(rep)
	if err == nil && m.control != nil {
		_, _ = io.WriteString(m.control, server.CtlReply+msg.id+" "+string(js)+"\n")
	}
	return nil
}

// paneList lists the panes of tenant, or of all tenants, by tenant, tab
// number and position.
func (m *model) paneList(tenant string) []server.Pane {
	tabs := slices.Clone(m.tabs)
	slices.SortStableFunc(tabs, func(a, b *tab) int {
		if c := strings.Compare(a.tenant, b.tenant); c != 0 {
			return c
		}
		return a.num - b.num
	})
	shown := m.tab()
	var out []server.Pane
	for _, t := range tabs {
		if t.root == nil || tenant != "" && t.tenant != tenant {
			continue
		}
		for i, p := range t.root.panes() {
			cols, rows := p.scr.size()
			out = append(out, server.Pane{
				ID:      fmt.Sprintf("%s/%d.%d", t.tenant, t.num, i+1),
				Tenant:  t.tenant,
				Tab:     t.num,
				Pane:    i + 1,
				Host:    p.label(),
				Name:    t.name,
				State:   paneState(p),
				Focused: t == shown && t.focus == p,
				Cols:    cols,
				Rows:    rows,
			})
		}
	}
	return out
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

// findPane resolves a pane given as tenant/tab.pane, tab.pane or tab (the
// focused pane of that tab; without a tenant, of tenant or else the
// current one), or a host shown in exactly one pane.
func (m *model) findPane(id, tenant string) (*pane, server.Pane, error) {
	if tenant == "" {
		tenant = m.tenant
	}
	all := m.paneList("")
	pick := func(match func(server.Pane) bool) (*pane, server.Pane, error) {
		var hits []server.Pane
		for _, p := range all {
			if match(p) {
				hits = append(hits, p)
			}
		}
		switch len(hits) {
		case 0:
			return nil, server.Pane{}, fmt.Errorf("no pane %s (sx pane ls lists them)", id)
		case 1:
			return m.paneByID(hits[0]), hits[0], nil
		}
		ids := make([]string, len(hits))
		for i, h := range hits {
			ids[i] = h.ID
		}
		return nil, server.Pane{}, fmt.Errorf("%d panes match %s: %s", len(hits), id, strings.Join(ids, ", "))
	}
	t, rest, full := strings.Cut(id, "/")
	if !full {
		t, rest = tenant, id
	}
	if num, sub, ok := strings.Cut(rest, "."); ok && isNum(num) && isNum(sub) {
		return pick(func(p server.Pane) bool {
			return p.Tenant == t && strconv.Itoa(p.Tab) == num && strconv.Itoa(p.Pane) == sub
		})
	}
	if isNum(rest) {
		return pick(func(p server.Pane) bool {
			return p.Tenant == t && strconv.Itoa(p.Tab) == rest && m.paneByID(p) == m.tabOf(p).focus
		})
	}
	if full {
		return pick(func(p server.Pane) bool { return p.Tenant == t && p.Host == rest })
	}
	return pick(func(p server.Pane) bool { return p.Host == id })
}

func (m *model) tabOf(sp server.Pane) *tab {
	for _, t := range m.tabs {
		if t.tenant == sp.Tenant && t.num == sp.Tab && t.root != nil {
			return t
		}
	}
	return nil
}

func (m *model) paneByID(sp server.Pane) *pane {
	if t := m.tabOf(sp); t != nil {
		if ps := t.root.panes(); sp.Pane <= len(ps) {
			return ps[sp.Pane-1]
		}
	}
	return nil
}

// sendKeys are the key names of sx pane send: text for the session's pty,
// or a key the emulator encodes (arrows follow the cursor key mode).
var sendKeys = map[string]uv.KeyPressEvent{
	"up": {Code: uv.KeyUp}, "down": {Code: uv.KeyDown}, "left": {Code: uv.KeyLeft}, "right": {Code: uv.KeyRight},
	"home": {Code: uv.KeyHome}, "end": {Code: uv.KeyEnd}, "pgup": {Code: uv.KeyPgUp}, "pgdown": {Code: uv.KeyPgDown},
	"delete": {Code: uv.KeyDelete},
}

var sendText = map[string]string{"enter": "\r", "tab": "\t", "esc": "\x1b", "bs": "\x7f", "space": " "}

// CheckKeys checks key names as sx pane send takes them; nil when all are
// known.
func CheckKeys(names []string) error {
	_, err := keyInput(names)
	return err
}

// keyInput checks the key names; C-a … C-z, C-[ C-\ C-] C-^ C-_ C-@ are
// control characters.
func keyInput(names []string) ([]any, error) {
	var out []any
	for _, k := range names {
		lk := strings.ToLower(k)
		if t, ok := sendText[lk]; ok {
			out = append(out, t)
			continue
		}
		if e, ok := sendKeys[lk]; ok {
			out = append(out, e)
			continue
		}
		if c, ok := strings.CutPrefix(lk, "c-"); ok && len(c) == 1 && (c[0] >= 'a' && c[0] <= 'z' || strings.Contains("[\\]^_@", c)) {
			out = append(out, string(rune(strings.ToUpper(c)[0]&0x1f)))
			continue
		}
		return nil, fmt.Errorf("unknown key %q (sx pane -h lists them)", k)
	}
	return out, nil
}

func (s *screen) sendInput(text string, keys []any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchored, s.sel = false, false
	if text != "" {
		s.vt.SendText(text)
	}
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			s.vt.SendText(k)
		case uv.KeyPressEvent:
			s.vt.SendKey(k)
		}
	}
}

// plain is the text of the last n lines of history and screen, or of the
// screen alone for n 0, without colours; trailing blanks are trimmed and
// trailing empty rows of the screen dropped.
func (s *screen) plain(n int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	text := func(line uv.Line) string {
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
	var rows []string
	for y := range s.vt.Height() {
		rows = append(rows, text(s.cells(s.added+y)))
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	if n <= 0 {
		return rows
	}
	rows = rows[max(0, len(rows)-n):]
	k := min(len(s.hist), n-len(rows))
	out := make([]string, 0, k+len(rows))
	for l := s.added - k; l < s.added; l++ {
		out = append(out, text(s.cells(l)))
	}
	return append(out, rows...)
}

func isNum(s string) bool {
	_, err := strconv.ParseUint(s, 10, 16)
	return err == nil
}
