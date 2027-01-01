package tui

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"weak"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/ttyio"
)

// A client can detach before the renderer shuts down. Leave its keyboard
// stack and width mode untouched. Ultraviolet expects autowrap on for
// combining marks at the margin and disables it around plain corner cells.
var terminalModes = []string{
	ansi.SetModifyOtherKeys2, "",
	ansi.ResetModifyOtherKeys, "",
	ansi.PushKittyKeyboard(1), "",
	ansi.PopKittyKeyboard(1), "",
	ansi.RequestKittyKeyboard, "",
	ansi.RequestModeUnicodeCore, "",
	ansi.SetModeUnicodeCore, "",
	ansi.ResetModeUnicodeCore, "",
	ansi.SetModeAltScreenSaveCursor, ansi.SetModeAltScreenSaveCursor + ansi.SetModeAutoWrap,
}

var filterModes = strings.NewReplacer(terminalModes...)

type terminalOutput struct {
	*os.File
	mu                sync.Mutex
	pending           []byte
	replay            bool
	visible, mouseOff bool
	input             *pasteReader
	release, restored bool
	initial           *term.State
	shape             string
}

func (o *terminalOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := len(p)
	if len(o.pending) > 0 {
		p = append(o.pending, p...)
		o.pending = nil
	}
	if i := bytes.LastIndexByte(p, '\x1b'); i >= 0 && incompleteMode(p[i:]) {
		o.pending = bytes.Clone(p[i:])
		p = p[:i]
	}
	wire := filterModes.Replace(string(p))
	// Bubble Tea still reads terminal replies after closing its renderer.
	// The attached client owns the final switch back to the main screen.
	if o.input != nil && strings.Contains(wire, ansi.ResetModeAltScreenSaveCursor) {
		o.input.quitting.Store(true)
		wire = strings.ReplaceAll(wire, ansi.ResetModeAltScreenSaveCursor, "")
		o.release = true
	}
	if o.replay {
		wire = o.modes() + wire
		o.replay = false
	}
	o.observe(wire)
	if _, err := io.WriteString(ttyio.Foreground(o.File), wire); err != nil {
		return 0, err
	}
	return n, nil
}

// A cancelled fallback reader can still be in poll after Run returns.
func (r *pasteReader) stop() {
	r.quitting.Store(true)
	r.reading.Lock()
	r.stopped = true
	r.reading.Unlock()
}

// Bubble Tea prints panic diagnostics after restoring termios, before
// Run returns. At its final Fd call the reply drain has finished. Restore
// the same input state here so the screen can switch before diagnostics.
func (o *terminalOutput) beforeRestore() {
	fd := int(o.input.File.Fd())
	if o.initial != nil && !ttyio.Background(fd) && term.Restore(fd, o.initial) == nil {
		o.restore()
	}
}

func (o *terminalOutput) restore() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.restored {
		return
	}
	o.restored = true
	modes := ansi.SetModeAutoWrap + ansi.SetCursorStyle(0)
	if o.release {
		modes += ansi.ResetModeAltScreenSaveCursor
	}
	_, _ = io.WriteString(ttyio.Foreground(o.File), modes)
}

var cursorStyles = []string{
	ansi.SetCursorStyle(0), ansi.SetCursorStyle(1), ansi.SetCursorStyle(2), ansi.SetCursorStyle(3),
	ansi.SetCursorStyle(4), ansi.SetCursorStyle(5), ansi.SetCursorStyle(6),
}

var reportedModes = append([]string{
	ansi.ResetModeAltScreenSaveCursor,
	ansi.ShowCursor, ansi.HideCursor, ansi.SetModeMouseButtonEvent, ansi.ResetModeMouseButtonEvent,
}, cursorStyles...)

func incompleteMode(tail []byte) bool {
	for _, mode := range reportedModes {
		if len(tail) < len(mode) && strings.HasPrefix(mode, string(tail)) {
			return true
		}
	}
	for i := 0; i < len(terminalModes); i += 2 {
		mode := terminalModes[i]
		if len(tail) < len(mode) && strings.HasPrefix(mode, string(tail)) {
			return true
		}
	}
	return false
}

type attachedMsg struct{ id uint64 }

// View can run several times before a flush. Replay only the modes that
// actually reached the previous terminal, before applying the next diff.
func (o *terminalOutput) observe(wire string) {
	o.visible = modeChanged(wire, ansi.ShowCursor, ansi.HideCursor, o.visible)
	o.mouseOff = modeChanged(wire, ansi.ResetModeMouseButtonEvent, ansi.SetModeMouseButtonEvent, o.mouseOff)
	if !strings.Contains(wire, " q") {
		return
	}
	last := -1
	for _, style := range cursorStyles {
		if i := strings.LastIndex(wire, style); i > last {
			last, o.shape = i, style
		}
	}
}

func modeChanged(wire, on, off string, current bool) bool {
	a, b := strings.LastIndex(wire, on), strings.LastIndex(wire, off)
	if a == b {
		return current
	}
	return a > b
}

func (o *terminalOutput) modes() string {
	var modes string
	if o.mouseOff {
		modes += ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseExtSgr
	}
	if o.visible {
		modes += o.shape + ansi.ShowCursor
	}
	return modes
}

func (o *terminalOutput) clientModes(m tea.Model, msg tea.Msg) tea.Msg {
	if paste, ok := msg.(tea.PasteMsg); ok {
		if body, err := hex.DecodeString(paste.Content); err == nil {
			paste.Content = string(body)
		}
		return paste
	}
	attached, ok := msg.(attachedMsg)
	if !ok {
		return msg
	}
	m.(*model).claimClient(attached.id)
	o.mu.Lock()
	o.replay = true
	o.mu.Unlock()
	return tea.RawMsg{Msg: ansi.SetModeAutoWrap}
}

func (m *model) claimClient(id uint64) {
	if id != 0 && m.ownerID == id {
		return
	}
	m.ownerID = id
	m.loginCancelUntil = time.Time{}
	if m.conn != nil {
		m.conn.prefix = false
		// Ordered clients start at 1. An untagged attach can be a takeover.
		if id != 1 {
			if m.conn.typedErr != "" && m.status == m.conn.typedErr {
				m.setStatus("", false)
			}
			m.conn.clearTypeAhead()
		}
	}
	m.pasting = nil
	m.bracket = nil
	m.resetMouse()
	m.repeatTill = time.Time{}
	m.prefix, m.blurred, m.pending = false, false, ""
}

func (m *model) resetMouse() {
	if m.drag != nil {
		m.drag.scr.selClear()
	} else if s := m.pressScr.Value(); s != nil {
		s.selClear()
	}
	m.stopDrag()
	m.down, m.uiPress = nil, false
	m.clickRow, m.clickAt = 0, time.Time{}
	m.dragAt, m.pressPt = point{}, point{}
	m.clicks, m.pressAt = 0, time.Time{}
	m.pressTab, m.pressScr = weak.Pointer[tab]{}, weak.Pointer[screen]{}
	m.mouseDrag, m.mouseButton, m.border = nil, tea.MouseNone, nil
}

// The renderer must measure the same graphemes as sx's pane layout.
// The physical terminal may change between clients, so leave its modes alone.
func graphemeWidth() tea.Msg {
	return tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet}
}
