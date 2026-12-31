package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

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
	if field, err := applyFormAddress(&h, v(fPort)); err != nil {
		return h, field, err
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

func applyFormAddress(h *config.Host, port string) (int, error) {
	h.Port = 0
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fPort, fmt.Errorf("port must be 1-65535")
		}
		h.Port = n
	}
	if strings.ContainsAny(h.Host, "@:") {
		addr, err := config.ParseAddress(h.Host)
		if err != nil {
			return fAddress, err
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
		return fAddress, fmt.Errorf("address is required")
	}
	return -1, nil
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
