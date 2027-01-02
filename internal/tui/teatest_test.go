package tui

import (
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"
	"github.com/charmbracelet/x/vt"
)

type testModel struct {
	*teatest.TestModel
	readOutput func() []byte
	t          *testing.T
	screen     *vt.Emulator
	before     string
	tail       string
}

func start(t *testing.T, o Options) *testModel {
	t.Helper()
	tm := testScreen(t)
	tm.TestModel = teatest.NewTestModel(t, New(o), teatest.WithInitialTermSize(tm.screen.Width(), tm.screen.Height()))
	t.Cleanup(func() { _ = tm.Quit() })
	tm.readOutput = func() []byte {
		raw, err := io.ReadAll(tm.Output())
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	return tm
}

func testScreen(t *testing.T) *testModel {
	t.Helper()
	const w, h = 110, 30
	screen := vt.NewEmulator(w, h)
	// Terminal queries write replies to a synchronous pipe.
	go io.Copy(io.Discard, screen)
	t.Cleanup(func() { _ = screen.Close() })
	// Bubble Tea assumes LF maps to CRLF with non-TTY input on Unix.
	if _, err := screen.WriteString(ansi.SetModeLineFeedNewLine); err != nil {
		t.Fatal(err)
	}
	return &testModel{t: t, screen: screen}
}

// Discard stale matches before the first input in a burst. A second wait
// without intervening input can still match the same screen.
func (tm *testModel) beforeInput() {
	if tm.before == "" {
		tm.before = tm.text()
	}
}

func (tm *testModel) Send(msg tea.Msg) {
	tm.beforeInput()
	tm.TestModel.Send(msg)
}

func (tm *testModel) Type(s string) {
	tm.beforeInput()
	tm.TestModel.Type(s)
}

// Emulator.String trims spaces that delimit tab titles and prompts.
func (tm *testModel) text() string {
	raw := tm.readOutput()
	const mark = "\x1b_sx"
	wire := tm.tail + string(raw)
	if strings.Contains(wire, mark) {
		tm.t.Fatal("internal mark reached the terminal")
	}
	tm.tail = wire[max(0, len(wire)-len(mark)+1):]
	if _, err := tm.screen.Write(raw); err != nil {
		tm.t.Fatal(err)
	}
	var b strings.Builder
	for y := range tm.screen.Height() {
		for x := range tm.screen.Width() {
			b.WriteString(tm.screen.CellAt(x, y).Content)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func waitScreen(t *testing.T, tm *testModel, what string, match func(string) bool) {
	t.Helper()
	eventually(t, what, func() bool {
		screen := tm.text()
		return screen != tm.before && match(screen)
	})
	tm.before = ""
}

func waitFor(t *testing.T, tm *testModel, s string) {
	t.Helper()
	waitAll(t, tm, s)
}

func waitAll(t *testing.T, tm *testModel, ss ...string) {
	t.Helper()
	waitScreen(t, tm, strings.Join(ss, ", "), func(screen string) bool {
		for _, s := range ss {
			if !strings.Contains(screen, s) {
				return false
			}
		}
		return true
	})
}
