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
		switch k.String() {
		case "ctrl+v":
			if f.focus != fAuth {
				return m.pasteInto(&f.in[f.focus])
			}
		case "ctrl+d":
			if f.settings && f.preset != "" {
				f.deletePreset(m)
				return nil
			}
		case "esc", "ctrl+c":
			if f.dirty() {
				m.ov = &confirm{ttl: "discard", text: []string{"Discard changes? [y/N]"},
					yes: func(m *model) tea.Cmd { m.setStatus("not saved", false); return nil },
					no:  func(m *model) tea.Cmd { m.ov = f; return nil },
				}
				return nil
			}
			m.close(f)
			m.setStatus("not saved", false)
			return nil
		case "tab", "down":
			f.setFocus(f.focus + 1)
			return nil
		case "shift+tab", "up":
			f.setFocus(f.focus - 1)
			return nil
		case "enter":
			if f.focus < f.last {
				f.setFocus(f.focus + 1)
				return nil
			}
			return f.save(m)
		case "ctrl+s":
			return f.save(m)
		case " ", "left", "right":
			if f.focus == fAuth {
				f.toggleAuth()
				return nil
			}
		case "k", "K":
			if f.focus == fAuth {
				f.in[fAuth].SetValue("key")
				return nil
			}
		case "p", "P":
			if f.focus == fAuth {
				f.in[fAuth].SetValue("password")
				return nil
			}
		}
		if f.focus == fAuth {
			return nil // auth is a key/password choice, not free text
		}
	}
	var cmd tea.Cmd
	f.in[f.focus], cmd = f.in[f.focus].Update(msg)
	return cmd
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

// host builds the host from the fields. On error it also returns the field
// to focus, or -1 if none can be determined.
func (f *hostForm) host() (config.Host, int, error) {
	v := func(i int) string { return strings.TrimSpace(f.in[i].Value()) }
	h := f.orig
	h.Name, h.Host, h.User, h.Identity, h.Jump, h.Auth = v(fName), v(fAddress), v(fUser), v(fKey), v(fJump), v(fAuth)
	h.Preset = v(fPreset)
	h.Direct = h.Jump == "!"
	if h.Direct {
		h.Jump = ""
	}
	h.Port = 0
	if p := v(fPort); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return h, fPort, fmt.Errorf("port must be 1-65535")
		}
		h.Port = n
	}
	if strings.ContainsAny(h.Host, "@:") {
		addr, err := config.ParseAddress(h.Host)
		if err != nil {
			return h, fAddress, err
		}
		h.Host = addr.Host
		if addr.User != "" {
			h.User = addr.User
		}
		if addr.Port != 0 {
			h.Port = addr.Port
		}
	}
	if h.Host == "" {
		return h, fAddress, fmt.Errorf("address is required")
	}
	if h.Name == "" {
		h.Name = app.CopyName(f.tenant, h.Host)
	}
	h.Groups = nil
	for _, g := range strings.FieldsFunc(v(fGroups), func(r rune) bool { return r == ',' || r == ' ' }) {
		h.Groups = append(h.Groups, g)
	}
	if field, err := f.readNoteAndOptions(&h); err != nil {
		return h, field, err
	}
	if f.in[fPassword].Value() != "" {
		h.Auth = "password"
	}
	if err := h.Validate(); err != nil {
		return h, fieldForError(err.Error()), err
	}
	return h, -1, nil
}

// fieldForError maps a plain-text error from internal/config or internal/app
// to the field it is about, best effort since those errors are not
// structured; returns -1 if no field can be determined.
func fieldForError(msg string) int {
	switch {
	case strings.Contains(msg, "already exists"), strings.Contains(msg, "host name"):
		return fName
	case strings.Contains(msg, "address"):
		return fAddress
	case strings.Contains(msg, "port"):
		return fPort
	case strings.Contains(msg, "user"):
		return fUser
	case strings.Contains(msg, "identity"):
		return fKey
	case strings.Contains(msg, "jump"):
		return fJump
	case strings.Contains(msg, "preset"):
		return fPreset
	case strings.Contains(msg, "group"):
		return fGroups
	case strings.Contains(msg, "note"):
		return fNote
	case strings.Contains(msg, "auth"):
		return fAuth
	case strings.Contains(msg, "option"):
		return fOptions
	default:
		return -1
	}
}

func (f *hostForm) writeHost(m *model, h config.Host) error {
	if f.old == "" {
		return app.AddHost(f.tenant, h)
	}
	err := app.UpdateHost(f.tenant, f.orig, h)
	if err != nil && !app.IsWarning(err) {
		m.reloadForReview(f.old)
	}
	return err
}

func (f *hostForm) save(m *model) tea.Cmd {
	if f.settings {
		return f.saveSettings(m)
	}
	h, field, err := f.host()
	if err != nil {
		f.err = err.Error()
		if field >= 0 {
			f.setFocus(field)
		}
		return nil
	}
	var replacement app.PasswordReplacement
	if pw := f.in[fPassword].Value(); pw != "" {
		if f.cfg == nil {
			f.err = "cannot check the login address, reopen the form"
			return nil
		}
		resolved := f.cfg.ResolveHost(h)
		replacement = app.PasswordReplacement{Value: pw, Address: app.Addr(&resolved)}
	}
	if f.old != "" && f.old != h.Name && app.VaultExists() {
		return f.renamePasswordHost(m, h, replacement)
	}
	err = f.writeHost(m, h)
	return f.finishSave(m, h, replacement, err)
}

func (f *hostForm) finishSave(m *model, h config.Host, replacement app.PasswordReplacement, err error) tea.Cmd {
	if err != nil && !app.IsWarning(err) {
		f.err = err.Error()
		if field := fieldForError(err.Error()); field >= 0 {
			f.setFocus(field)
		}
		return nil
	}
	m.close(f)
	m.reloadHosts(h.Name, hostRename{f.old, h.Name})
	if f.old != "" {
		m.search(false)
		if selected := m.selected(); selected == nil || selected.Name != h.Name {
			m.clearFilter(h.Name)
		}
	} else if m.typing {
		m.search(false)
		m.clearFilter(h.Name)
	}
	if err != nil {
		m.setStatus(err.Error(), true)
	} else {
		m.setStatus("saved "+h.Name, false)
	}
	if replacement.Value != "" {
		return m.savePassword(f.tenant, h.Name, replacement.Value, app.PasswordTarget{Address: replacement.Address}, err)
	}
	return nil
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
