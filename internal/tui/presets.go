package tui

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func (m *model) editSettings(cfg *app.SettingsSnapshot, name string, p config.Preset) tea.Cmd {
	title := "connection defaults"
	if name != "" {
		title = "preset · " + name
	}
	f := newHostForm(title, m.tenant, "", p.Apply(config.Host{}))
	f.settingsAt = cfg
	f.settings = true
	f.preset = name
	f.first, f.last = fPort, fJump
	f.setFocus(fUser)
	m.ov = f
	return textinput.Blink
}

func (m *model) connectionMenu() tea.Cmd {
	cfg, err := app.LoadListSettings(m.tenant, m.listCfg)
	if err != nil {
		m.setErr(err)
		return nil
	}
	u := &menu{ttl: "connection defaults & presets"}
	u.items = append(u.items, menuItem{"connection defaults…", func(m *model) tea.Cmd { return m.editSettings(cfg, "", cfg.Defaults) }})
	for _, name := range slices.Sorted(maps.Keys(cfg.Presets)) {
		p := cfg.Presets[name]
		h := p.Apply(cfg.Defaults.Apply(config.Host{}))
		label := "@" + name + "    " + h.User
		if h.Jump != "" {
			label += " via " + h.Jump
		}
		if h.Direct {
			label += " (direct)"
		}
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd { return m.editSettings(cfg, name, p) }})
	}
	u.items = append(u.items, menuItem{"+ new preset…", func(m *model) tea.Cmd {
		p := newPrompt("new preset", "name", false)
		p.submit = func(m *model, v string) tea.Cmd {
			v = strings.TrimSpace(v)
			if v == "" {
				p.err = "preset name is required"
				return nil
			}
			if _, ok := cfg.Presets[v]; ok {
				p.err = "preset already exists"
				return nil
			}
			if err := config.ValidatePresetName(v); err != nil {
				p.err = err.Error()
				return nil
			}
			return m.editSettings(cfg, v, config.Preset{})
		}
		m.ov = p
		return textinput.Blink
	}})
	m.ov = u
	return nil
}

func (f *hostForm) saveSettings(m *model) tea.Cmd {
	v := func(i int) string { return strings.TrimSpace(f.in[i].Value()) }
	p := config.Preset{User: v(fUser), Identity: v(fKey), Jump: v(fJump)}
	if p.Jump == "!" {
		p.Jump, p.Direct = "", true
	}
	if v(fPort) != "" {
		port, err := strconv.Atoi(v(fPort))
		if err != nil || port < 1 || port > 65535 {
			f.err = "port must be 1-65535"
			f.setFocus(fPort)
			return nil
		}
		p.Port = port
	}
	if err := app.SavePresetIfUnchanged(f.tenant, f.preset, &p, f.settingsAt); err != nil {
		if !app.IsWarning(err) {
			f.err = err.Error()
			return nil
		}
		m.setErr(err)
	} else {
		m.setStatus("saved "+f.ttl, false)
	}
	m.close(f)
	m.reload("")
	return nil
}

func (f *hostForm) canDeletePreset() bool {
	if f.settingsAt == nil || f.preset == "" {
		return false
	}
	_, saved := f.settingsAt.Presets[f.preset]
	return saved
}

func (f *hostForm) deletePreset(m *model) {
	m.ov = &confirm{ttl: "delete preset", text: []string{fmt.Sprintf("Delete preset %s? [y/N]", f.preset)},
		no: func(m *model) tea.Cmd { m.ov = f; return nil },
		yes: func(m *model) tea.Cmd {
			if err := app.SavePresetIfUnchanged(f.tenant, f.preset, nil, f.settingsAt); err != nil {
				m.setErr(err)
			} else {
				m.setStatus("deleted preset "+f.preset, false)
			}
			m.reload("")
			return nil
		}}
}

func (f *hostForm) inheritHints() {
	if f.cfg == nil || f.settings && f.preset == "" {
		return
	}
	p := f.cfg.Presets[strings.TrimSpace(f.in[fPreset].Value())]
	defaults := f.cfg.DefaultsFor(config.Host{Name: f.in[fName].Value(), NoDefaults: f.orig.NoDefaults})
	for _, item := range []struct {
		i              int
		preset, tenant string
	}{
		{fUser, p.User, defaults.User},
		{fKey, p.Identity, defaults.Identity},
		{fPort, portHint(p.Port), portHint(defaults.Port)},
		{fJump, jumpHint(p), jumpHint(defaults)},
	} {
		hint := fieldHints[item.i]
		if item.preset != "" {
			hint = item.preset + " (preset)"
		} else if item.tenant != "" {
			hint = item.tenant + " (tenant)"
		}
		if item.i == fJump && hint != fieldHints[fJump] {
			hint += " · ! direct"
		}
		f.in[item.i].Placeholder = hint
	}
}

func portHint(port int) string {
	if port == 0 {
		return ""
	}
	return strconv.Itoa(port)
}

func jumpHint(p config.Preset) string {
	if p.Direct {
		return "direct"
	}
	return p.Jump
}
