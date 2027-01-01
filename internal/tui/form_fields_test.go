package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestFormPresetKeys(t *testing.T) {
	setup(t, "lab")
	m := &model{tenant: "lab"}
	m.editSettings(nil, "dev", config.Preset{})
	f := m.ov.(*hostForm)
	f.in[fPort].SetValue("0")
	for _, tc := range []struct {
		key   tea.KeyPressMsg
		focus int
	}{
		{tea.KeyPressMsg{Code: tea.KeyUp}, fPort}, {tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, fJump}, {tea.KeyPressMsg{Code: tea.KeyTab}, fPort},
		{tea.KeyPressMsg{Code: tea.KeyEnter}, fUser}, {tea.KeyPressMsg{Code: tea.KeyDown}, fKey}, {tea.KeyPressMsg{Code: tea.KeyEnter}, fJump},
	} {
		if cmd := f.update(m, tc.key); cmd != nil || f.focus != tc.focus || !f.in[tc.focus].Focused() || f.err != "" {
			t.Fatalf("%s: focus %d, error %q", tc.key, f.focus, f.err)
		}
	}
	if cmd := f.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || f.err != "port must be 1-65535" || f.focus != fPort || !f.in[fPort].Focused() {
		t.Fatalf("enter on last field: focus %d, error %q", f.focus, f.err)
	}
}

func TestFormCancelPresetDeletion(t *testing.T) {
	setup(t, "lab")
	if err := app.SavePreset("lab", "dev", &config.Preset{}); err != nil {
		t.Fatal(err)
	}
	m := &model{tenant: "lab"}
	m.connectionMenu()
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyDown})
	m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	f := m.ov.(*hostForm)
	f.setFocus(fPort)
	f.in[fPort].SetValue("2222")
	f.update(m, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if m.ov.title() != "delete preset" {
		t.Fatalf("unexpected overlay %T", m.ov)
	}
	m.ov.update(m, digitKey("n"))
	if m.ov != f || f.in[fPort].Value() != "2222" || f.focus != fPort || !f.in[fPort].Focused() {
		t.Fatal("cancelling deletion lost the preset edit")
	}
}

func TestFormAuthKeys(t *testing.T) {
	f := hostFormWithConfig("add", "lab", "", config.Host{}, nil)
	m := &model{ov: f}
	f.setFocus(fAuth)
	for _, tc := range []struct {
		key  tea.KeyPressMsg
		want string
	}{
		{tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl}, ""},
		{tea.KeyPressMsg{Code: tea.KeyLeft}, "password"},
		{tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, "key"},
		{digitKey("P"), "password"}, {digitKey("K"), "key"},
		{tea.KeyPressMsg{Code: 'з', Text: "з", Mod: tea.ModAlt}, "key"},
		{tea.KeyPressMsg{Code: 'з', Mod: tea.ModCtrl}, "key"},
		{digitKey("з"), "password"}, {digitKey("л"), "key"},
		{digitKey("З"), "password"}, {digitKey("Л"), "key"},
		{digitKey("p"), "password"}, {digitKey("x"), "password"},
	} {
		if cmd := f.update(m, tc.key); cmd != nil || m.pasting != nil || f.in[fAuth].Value() != tc.want {
			t.Fatalf("%s: auth %q, want %q", tc.key, f.in[fAuth].Value(), tc.want)
		}
	}
	f.update(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m.ov.(*confirm).update(m, digitKey("n"))
	if m.ov != f || f.focus != fAuth || !f.in[fAuth].Focused() || f.in[fAuth].Value() != "password" {
		t.Fatal("cancelling discard lost the auth choice")
	}
}

func TestFormAuthShortcutsIgnoreText(t *testing.T) {
	m := openHostForPaste(t, fAuth)
	f := m.ov.(*hostForm)
	m.Update(digitKey("k"))
	pasteFormText(m, "з")
	f.setFocus(fNote)
	m.Update(digitKey("з"))
	pasteFormText(m, "Л")
	if got := f.in[fNote].Value(); got != "зЛ" {
		t.Errorf("note = %q, want зЛ", got)
	}
	if got := f.in[fAuth].Value(); got != "key" {
		t.Errorf("auth = %q, want key", got)
	}
}

func TestFormPartialAddress(t *testing.T) {
	orig := config.Host{Name: "web", Host: "example.com", Port: 22, Groups: []string{"old"}}
	f := hostFormWithConfig("edit", "lab", orig.Name, orig, nil)
	f.in[fAddress].SetValue("deploy@host:0")
	f.in[fUser].SetValue(" user ")
	f.in[fJump].SetValue(" ! ")
	f.in[fGroups].SetValue("new")
	for _, tc := range []struct {
		port        string
		field, want int
	}{
		{"0", fPort, 0}, {"2222", fAddress, 2222},
	} {
		f.in[fPort].SetValue(tc.port)
		h, field, err := f.host()
		if err == nil || field != tc.field || h.Port != tc.want || h.Host != "deploy@host:0" || h.User != "user" {
			t.Fatalf("port %s: host %+v, field %d, error %v", tc.port, h, field, err)
		}
		if !h.Direct || h.Jump != "" || !slices.Equal(h.Groups, []string{"old"}) {
			t.Fatalf("unexpected partial host %+v", h)
		}
	}
}

func TestFormGeneratedName(t *testing.T) {
	setup(t, "lab")
	if err := app.AddHost("lab", config.Host{Name: "web", Host: "example.com"}); err != nil {
		t.Fatal(err)
	}
	f := hostFormWithConfig("add", "lab", "", config.Host{}, nil)
	f.in[fAddress].SetValue("deploy@web:2222")
	f.in[fGroups].SetValue("a, b  a")
	f.in[fPassword].SetValue(" ")
	h, field, err := f.host()
	if err != nil || field != -1 || h.Name != "web-2" || h.Auth != "password" || !slices.Equal(h.Groups, []string{"a", "b", "a"}) {
		t.Fatalf("host %+v, field %d, error %v", h, field, err)
	}
}

func TestFormErrorFieldOrder(t *testing.T) {
	for _, tc := range []struct {
		msg   string
		field int
	}{
		{"address already exists", fName}, {"address in host name", fName},
		{"port address", fAddress}, {"user port", fPort}, {"identity user", fUser},
		{"jump identity", fKey}, {"preset jump", fJump}, {"group preset", fPreset},
		{"note group", fGroups}, {"auth note", fNote}, {"option auth", fAuth},
		{"unknown option", fOptions}, {"PORT", -1}, {"", -1},
	} {
		if got := fieldForError(tc.msg); got != tc.field {
			t.Errorf("%q: field %d, want %d", tc.msg, got, tc.field)
		}
	}
}
