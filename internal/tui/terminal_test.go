package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestTerminalModeFragments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &terminalOutput{File: f}
	start := ansi.SetModeAltScreenSaveCursor
	content := "a" + ansi.SetCursorStyle(3) + "界" + ansi.ShowCursor +
		ansi.ResetModeAutoWrap + "!" + ansi.SetModeAutoWrap
	wire := start + ansi.SetModifyOtherKeys2 + ansi.PushKittyKeyboard(1) +
		ansi.RequestKittyKeyboard + ansi.RequestModeUnicodeCore + ansi.SetModeUnicodeCore + content + ansi.ResetModeUnicodeCore +
		ansi.PopKittyKeyboard(1) + ansi.ResetModifyOtherKeys
	for _, b := range []byte(wire) {
		if n, err := out.Write([]byte{b}); err != nil || n != 1 {
			t.Fatalf("write: %d, %v", n, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != start+ansi.SetModeAutoWrap+content {
		t.Fatalf("output %q, %v", data, err)
	}
}

func TestAttachReplaysModes(t *testing.T) {
	m := &model{frame: withCursor("a" + cellMark(5))}
	m.pasting = &inputPaste{}
	m.prefix = true
	m.blurred = true
	var out terminalOutput
	out.observe(ansi.ResetModeMouseButtonEvent + ansi.SetCursorStyle(5) + ansi.ShowCursor)
	got := out.clientModes(m, attachedMsg{}).(tea.RawMsg)
	want := ansi.SetModeAutoWrap + ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseExtSgr +
		ansi.SetCursorStyle(5) + ansi.ShowCursor
	if got.Msg.(string)+out.modes() != want || !out.replay || m.pasting != nil || m.prefix || m.blurred {
		t.Fatalf("modes %q, paste %t, prefix %t, blur %t", got.Msg, m.pasting != nil, m.prefix, m.blurred)
	}
}

func TestAttachSkipsUnflushedCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &terminalOutput{File: f}
	m := &model{frame: withCursor("a" + cellMark(5))}
	out.observe(ansi.ShowCursor + ansi.HideCursor)
	raw := out.clientModes(m, attachedMsg{}).(tea.RawMsg)
	if _, err := out.Write([]byte(raw.Msg.(string))); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != ansi.SetModeAutoWrap {
		t.Fatalf("stale cursor: %q, %v", data, err)
	}
}

func TestPasteKeepsDestination(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.Update(tea.PasteStartMsg{})
	p := newPrompt("key", "value", true)
	m.ov = p
	m.Update(tea.PasteMsg{Content: "stale"})
	m.Update(tea.PasteEndMsg{})
	if p.in.Value() != "" {
		t.Fatal("paste crossed into a new prompt")
	}
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.PasteMsg{Content: "current"})
	m.Update(tea.PasteEndMsg{})
	if p.in.Value() != "current" {
		t.Fatal("lost paste in the same prompt")
	}
}

func TestAttachCancelsResizeRepeat(t *testing.T) {
	m := &model{repeatTill: time.Now().Add(time.Hour)}
	var out terminalOutput
	out.clientModes(m, attachedMsg{})
	if !m.repeatTill.IsZero() {
		t.Fatal("resize repeat survived takeover")
	}
}

func TestAttachClearsLoginPrefix(t *testing.T) {
	for _, msg := range []tea.Msg{tea.KeyPressMsg{Code: 'x', Text: "x"}, tea.PasteMsg{Content: "abc"}} {
		c := &connecting{s: &app.Session{}}
		m := &model{conn: c, ov: c}
		c.update(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		if !c.prefix {
			t.Fatal("login prefix was not armed")
		}
		var out terminalOutput
		out.clientModes(m, attachedMsg{})
		c.update(m, msg)
		if len(c.typed) != 1 || c.typed[0] != msg {
			t.Errorf("login lost the new client's first %T", msg)
		}
	}
}
