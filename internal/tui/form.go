package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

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
	nFields
)

var fieldLabels = [nFields]string{"name", "address", "port", "user", "key", "jump", "groups", "note", "auth", "password", "options"}

var fieldHints = [nFields]string{
	"web1 (default: the address)",
	"host, IP or user@host:port",
	"22",
	"login user",
	"~/.ssh/id_ed25519",
	"saved host of this tenant",
	"prod, web",
	"free text",
	"key | password",
	"stored in the vault (master password)",
	"ServerAliveInterval=30; ForwardAgent=no",
}

// hostForm adds (old == "") or edits a host.
type hostForm struct {
	ttl    string
	old    string
	orig   config.Host
	in     [nFields]textinput.Model
	focus  int
	err    string
	tenant string
}

func newHostForm(title, tenant, old string, h config.Host) *hostForm {
	f := &hostForm{ttl: title, old: old, orig: h, tenant: tenant}
	vals := [nFields]string{
		h.Name, h.Host, "", h.User, h.Identity, h.Jump,
		strings.Join(h.Groups, ", "), h.Note, h.Auth, "", formatOptions(h.Options),
	}
	if h.Port != 0 {
		vals[fPort] = strconv.Itoa(h.Port)
	}
	for i := range f.in {
		in := textinput.New()
		in.Prompt = ""
		in.CharLimit = 512
		in.Placeholder = fieldHints[i]
		in.SetValue(vals[i])
		if i == fPassword {
			in.EchoMode = textinput.EchoPassword
			in.EchoCharacter = '•'
			if old != "" {
				in.Placeholder = "unchanged (ctrl+p manages passwords)"
			}
		}
		_ = in.Cursor.SetMode(cursor.CursorStatic)
		f.in[i] = in
	}
	f.setFocus(fName)
	if old == "" && h.Name == "" {
		f.setFocus(fAddress)
	}
	return f
}

func (f *hostForm) setFocus(i int) {
	f.in[f.focus].Blur()
	f.focus = (i + nFields) % nFields
	f.in[f.focus].Focus()
}

func (f *hostForm) title() string { return f.ttl }
func (f *hostForm) hints() string {
	return "tab/↑↓ field · enter next · ctrl+s save · esc cancel"
}

func (f *hostForm) update(m *model, msg tea.Msg) tea.Cmd {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc", "ctrl+c":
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
			if f.focus < nFields-1 {
				f.setFocus(f.focus + 1)
				return nil
			}
			return f.save(m)
		case "ctrl+s":
			return f.save(m)
		case " ", "left", "right":
			if f.focus == fAuth {
				if f.in[fAuth].Value() == "password" {
					f.in[fAuth].SetValue("key")
				} else {
					f.in[fAuth].SetValue("password")
				}
				return nil
			}
		}
	}
	var cmd tea.Cmd
	f.in[f.focus], cmd = f.in[f.focus].Update(msg)
	return cmd
}

func (f *hostForm) view(w, h int) []string {
	out := []string{""}
	for i := range f.in {
		f.in[i].Width = max(10, w-14)
		label := fmt.Sprintf("%-9s", fieldLabels[i])
		if i == f.focus {
			label = stSel.Render(label)
		} else {
			label = stDim.Render(label)
		}
		out = append(out, " "+label+"  "+f.in[i].View())
	}
	out = append(out, "")
	if f.err != "" {
		out = append(out, stErr.Render(f.err))
	}
	return out
}

// host builds the host from the fields.
func (f *hostForm) host() (config.Host, error) {
	v := func(i int) string { return strings.TrimSpace(f.in[i].Value()) }
	h := f.orig
	h.Name, h.Host, h.User, h.Identity, h.Jump, h.Note, h.Auth = v(fName), v(fAddress), v(fUser), v(fKey), v(fJump), v(fNote), v(fAuth)
	h.Port = 0
	if p := v(fPort); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return h, fmt.Errorf("port must be 1-65535")
		}
		h.Port = n
	}
	if strings.ContainsAny(h.Host, "@:") {
		u, hn, p, err := config.ParseAddress(h.Host)
		if err != nil {
			return h, err
		}
		h.Host = hn
		if u != "" {
			h.User = u
		}
		if p != 0 {
			h.Port = p
		}
	}
	if h.Host == "" {
		return h, fmt.Errorf("address is required")
	}
	if h.Port == 22 {
		h.Port = 0
	}
	if h.Name == "" {
		h.Name = app.CopyName(f.tenant, h.Host)
	}
	h.Groups = nil
	for _, g := range strings.FieldsFunc(v(fGroups), func(r rune) bool { return r == ',' || r == ' ' }) {
		h.Groups = append(h.Groups, g)
	}
	opts, err := parseOptions(v(fOptions))
	if err != nil {
		return h, err
	}
	h.Options = opts
	if f.in[fPassword].Value() != "" {
		h.Auth = "password"
	}
	return h, h.Validate()
}

func (f *hostForm) save(m *model) tea.Cmd {
	h, err := f.host()
	if err != nil {
		f.err = err.Error()
		return nil
	}
	pw := f.in[fPassword].Value()
	t := f.tenant
	if f.old == "" {
		err = app.AddHost(t, h)
	} else {
		err = app.UpdateHost(t, f.old, h)
	}
	if err != nil && !app.IsWarning(err) {
		f.err = err.Error()
		return nil
	}
	m.close(f)
	m.reload(h.Name)
	if err != nil {
		m.setStatus(err.Error(), true)
	} else {
		m.setStatus("saved "+h.Name, false)
	}
	switch {
	case pw != "":
		return m.storePassword(t, h.Name, pw)
	case f.old != "" && f.old != h.Name && f.orig.IsPassword() && app.VaultExists(t):
		old, name := f.old, h.Name
		return m.askMaster(t, "move stored password of "+old+" to "+name,
			func(master string) error { return app.MovePassword(t, master, old, name) },
			func(m *model, err error) tea.Cmd {
				if err != nil {
					m.setStatus("password of "+old+" not moved: "+err.Error(), true)
				} else {
					m.setStatus("saved "+name+" (password moved)", false)
				}
				return nil
			})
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
		parts = append(parts, k+"="+o[k])
	}
	return strings.Join(parts, "; ")
}

func parseOptions(s string) (map[string]string, error) {
	if s == "" {
		return nil, nil
	}
	out := map[string]string{}
	for _, p := range strings.Split(s, ";") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			k, v, ok = strings.Cut(p, " ")
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || v == "" {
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
