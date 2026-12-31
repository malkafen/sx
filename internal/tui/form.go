package tui

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

const (
	fName = iota
	fAddress
	fPort
	fUser
	fKey
	fJump
	fGroups
	fNote
	fAuth
	fPassword
	fOptions
	fPreset
	nFields
)

var fieldLabels = [nFields]string{"name", "address", "port", "user", "key", "jump", "groups", "note", "auth", "password", "options", "preset"}

var fieldHints = [nFields]string{
	"web1 (default: the address)",
	"host, IP or user@host:port",
	"22",
	"login user",
	"~/.ssh/id_ed25519",
	"saved host · ! direct · blank inherits",
	"prod, web",
	"free text",
	"key | password",
	"stored in the vault (master password)",
	"ServerAliveInterval=30; ForwardAgent=no",
	"tenant defaults",
}

// hostForm adds (old == "") or edits a host.
type hostForm struct {
	cfg         *config.HostsFile
	settingsAt  *app.SettingsSnapshot
	settings    bool
	preset      string
	first, last int
	ttl         string
	old         string
	orig        config.Host
	in          [nFields]textinput.Model
	init        [nFields]string // values the form was opened with, for the esc dirty check
	focus, top  int
	err         string
	tenant      string
}

func newHostForm(title, tenant, old string, h config.Host) *hostForm {
	cfg, _ := config.LoadHosts(tenant)
	return hostFormWithConfig(title, tenant, old, h, cfg)
}

func hostFormWithConfig(title, tenant, old string, h config.Host, cfg *config.HostsFile) *hostForm {
	f := &hostForm{ttl: title, old: old, orig: h, tenant: tenant, cfg: cfg}
	f.last = fOptions
	if f.cfg != nil && (h.Preset != "" || len(f.cfg.Presets) > 0) {
		f.last = fPreset
	}
	vals := [nFields]string{
		h.Name, h.Host, "", h.User, h.Identity, h.Jump,
		strings.Join(h.Groups, ", "), h.Note, h.Auth, "", formatOptions(h.Options), h.Preset,
	}
	if h.Direct {
		vals[fJump] = "!"
	}
	if h.Port != 0 {
		vals[fPort] = strconv.Itoa(h.Port)
	}
	for i := range f.in {
		in := textinput.New()
		in.Prompt = ""
		in.CharLimit = max(512, utf8.RuneCountInString(vals[i]))
		in.Placeholder = fieldHints[i]
		in.SetValue(vals[i])
		if i == fPassword {
			in.EchoMode = textinput.EchoPassword
			in.EchoCharacter = '•'
			if old != "" {
				in.Placeholder = "unchanged (ctrl+p manages passwords)"
			}
		}
		_ = in.Cursor.SetMode(cursor.CursorHide)
		f.in[i] = in
		f.init[i] = in.Value()
	}
	if f.last == fPreset {
		f.in[fPreset].Placeholder = strings.Join(slices.Sorted(maps.Keys(f.cfg.Presets)), ", ")
	}
	f.setFocus(fName)
	return f
}

func (f *hostForm) dirty() bool {
	for i := range f.in {
		if f.in[i].Value() != f.init[i] {
			return true
		}
	}
	return false
}

func (f *hostForm) setFocus(i int) {
	f.in[f.focus].Blur()
	if i < f.first {
		i = f.last
	} else if i > f.last {
		i = f.first
	}
	f.focus = i
	f.in[f.focus].Focus()
}

func (f *hostForm) title() string { return f.ttl }
func (f *hostForm) hints() string {
	if f.settings && f.preset != "" {
		return "tab/↑↓ field · ctrl+s save · ctrl+d delete · esc cancel"
	}
	return "tab/↑↓ field · enter next · ctrl+s save · esc cancel"
}

func (f *hostForm) update(m *model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		key := k.String()
		if cmd, handled := f.formKey(m, key); handled {
			return cmd
		}
		if f.focus == fAuth {
			f.authKey(key)
			return nil // auth is a key/password choice, not free text
		}
		if key == "ctrl+v" {
			return m.pasteInto(&f.in[f.focus])
		}
	}
	var cmd tea.Cmd
	f.in[f.focus], cmd = f.in[f.focus].Update(msg)
	return cmd
}

func (f *hostForm) formKey(m *model, key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+d":
		if !f.settings || f.preset == "" {
			return nil, false
		}
		f.deletePreset(m)
	case "esc", "ctrl+c":
		f.cancelEdit(m)
	case "tab", "down":
		f.setFocus(f.focus + 1)
	case "shift+tab", "up":
		f.setFocus(f.focus - 1)
	case "enter":
		if f.focus < f.last {
			f.setFocus(f.focus + 1)
			return nil, true
		}
		return f.save(m), true
	case "ctrl+s":
		return f.save(m), true
	default:
		return nil, false
	}
	return nil, true
}

func (f *hostForm) cancelEdit(m *model) {
	if f.dirty() {
		m.ov = &confirm{ttl: "discard", text: []string{"Discard changes? [y/N]"},
			yes: func(m *model) tea.Cmd { m.setStatus("not saved", false); return nil },
			no:  func(m *model) tea.Cmd { m.ov = f; return nil },
		}
		return
	}
	m.close(f)
	m.setStatus("not saved", false)
}

func (f *hostForm) authKey(key string) {
	switch key {
	case " ", "left", "right":
		f.toggleAuth()
	case "k", "K":
		f.in[fAuth].SetValue("key")
	case "p", "P":
		f.in[fAuth].SetValue("password")
	}
}

// toggleAuth switches auth between key and password; an empty (unset) value
// behaves like "key", its effective default (see model.detail).
func (f *hostForm) toggleAuth() {
	cur := f.in[fAuth].Value()
	if cur == "" {
		cur = "key"
	}
	if cur == "key" {
		f.in[fAuth].SetValue("password")
	} else {
		f.in[fAuth].SetValue("key")
	}
}

func (f *hostForm) view(w, h int) []string {
	f.inheritHints()
	out := []string{""}
	n := h - 1
	if f.err != "" {
		n -= 2
	}
	n = max(1, n)
	f.top = max(f.first, min(f.top, f.focus, f.last-n+1))
	if f.focus >= f.top+n {
		f.top = f.focus - n + 1
	}
	for i := f.top; i <= min(f.last, f.top+n-1); i++ {
		setInputWidth(&f.in[i], max(1, w-14))
		label := fmt.Sprintf("%-9s", fieldLabels[i])
		if i == f.focus {
			label = stSel.Render(label)
		} else {
			label = stDim.Render(label)
		}
		val := inputView(f.in[i])
		if i == fAuth {
			val = f.authView(w - 12)
		}
		out = append(out, " "+label+"  "+val)
	}
	out = append(out, "")
	if f.err != "" {
		out = append(out, stErr.Render(f.err))
	}
	return out
}

// authView shows an empty (unset) auth as its default, "key".
func (f *hostForm) authView(w int) string {
	cur := f.in[fAuth].Value()
	if cur == "" {
		cur = "key"
	}
	if w < len("key | password") {
		return stSel.Render(cur)
	}
	opt := func(name string) string {
		if name == cur {
			return stSel.Render(name)
		}
		return stDim.Render(name)
	}
	return opt("key") + stDim.Render(" | ") + opt("password")
}

func formatOptions(o map[string]string) string {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := o[k]
		if strings.Contains(v, ";") || strings.TrimSpace(v) != v {
			v = `"` + v + `"`
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

// Stored values never contain double quotes, so the form can use them
// around values without changing the meaning of backslashes.
func splitOptions(s string) []string {
	var parts []string
	start := 0
	quoted := false
	for i, c := range s {
		switch c {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func parseOption(p string) (k, v string, ok bool) {
	k, v, ok = strings.Cut(p, "=")
	if !ok {
		k, v, ok = strings.Cut(p, " ")
	}
	k, v = strings.TrimSpace(k), strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return k, v, ok
}

func parseOptions(s string) (map[string]string, error) {
	if s == "" {
		return nil, nil
	}
	out := map[string]string{}
	for _, p := range splitOptions(s) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, ok := parseOption(p)
		if !ok || v == "" || strings.Contains(v, `"`) {
			return nil, fmt.Errorf("option %q: use Key=Value", p)
		}
		c, allowed := config.CanonicalOption(k)
		if !allowed {
			return nil, fmt.Errorf("ssh option %q is not allowed", k)
		}
		out[c] = v
	}
	return out, nil
}
