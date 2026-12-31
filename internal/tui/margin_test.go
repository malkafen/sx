package tui

import (
	"os"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

func TestTerminalRendererMargin(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "frames")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := uv.NewTerminalRenderer(&terminalOutput{File: f}, []string{"TERM=xterm-256color"})
	r.Resize(6, 3)
	r.EnterAltScreen()
	const top = "12345e\u0301"
	const middle = "界----"
	const corner = "a\u0301"
	for _, last := range []string{"!", corner} {
		buf := uv.NewScreenBuffer(6, 3)
		buf.Method = ansi.GraphemeWidth
		uv.NewStyledString(top+"\n"+middle+"\nabcde"+last).Draw(buf, buf.Bounds())
		r.Render(buf.RenderBuffer)
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	checkMarginModes(t, string(data), corner)
	screen := vt.NewEmulator(6, 3)
	defer screen.Close()
	if _, err := screen.Write(data); err != nil {
		t.Fatal(err)
	}
	if screen.String() != top+"\n"+middle+"\nabcde"+corner {
		t.Error("margin update damaged the screen")
	}
}

func checkMarginModes(t *testing.T, wire, corner string) {
	t.Helper()
	for _, cluster := range []string{"e\u0301", corner} {
		before, _, found := strings.Cut(wire, cluster)
		if !found || !modeChanged(before, ansi.SetModeAutoWrap, ansi.ResetModeAutoWrap, false) {
			t.Errorf("missing margin cluster %q with autowrap enabled", cluster)
		}
	}
	before, after, found := strings.Cut(wire, "界")
	if !found || modeChanged(before, ansi.SetModeAutoWrap, ansi.ResetModeAutoWrap, true) {
		t.Error("missing wide row wrap protection")
	}
	rowEnd, _, _ := strings.Cut(after, "!")
	if !strings.Contains(rowEnd, ansi.SetModeAutoWrap) {
		t.Error("autowrap stayed off after the wide row")
	}
	if !strings.Contains(wire, ansi.ResetModeAutoWrap+"!"+ansi.SetModeAutoWrap) {
		t.Error("missing plain corner wrap protection")
	}
	if !strings.Contains(wire, corner+"\r") {
		t.Error("pending wrap after the corner cluster")
	}
}
