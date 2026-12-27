package tui

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/x/ansi"
)

// The cursor is the terminal's own, as in tmux: it keeps the shape and
// blinking the terminal is set up with, or the shape a pane's program asks
// for (DECSCUSR). A view marks the cursor cell with cellMark; View turns the
// first mark into a position mark at the start of the frame (withCursor),
// and cursorOut, the program's output, moves the cursor there after each
// frame. The marks are APC strings: zero width for the renderer, and
// stripped before they reach the terminal.

var (
	cellRe = regexp.MustCompile("\x1b_sxc;[0-6]\x1b\\\\")
	posRe  = regexp.MustCompile("\x1b_sxp(?:;([0-9]+);([0-9]+);([0-6]))?\x1b\\\\")
)

// cellMark marks the cursor cell; shape is the DECSCUSR value, 0 for the
// terminal's default.
func cellMark(shape int) string {
	return "\x1b_sxc;" + strconv.Itoa(shape) + "\x1b\\"
}

// withCursor strips the cell marks of v and puts the position of the first
// one (or none: hidden) in front of v.
func withCursor(v string) string {
	pos := "\x1b_sxp\x1b\\"
	if loc := cellRe.FindStringIndex(v); loc != nil {
		head := v[:loc[0]]
		y := strings.Count(head, "\n")
		x := ansi.StringWidth(head[strings.LastIndex(head, "\n")+1:])
		pos = fmt.Sprintf("\x1b_sxp;%d;%d;%s\x1b\\", y, x, v[loc[1]-3:loc[1]-2])
		v = cellRe.ReplaceAllString(v, "")
	}
	return pos + v
}

func setInputWidth(in *textinput.Model, width int) {
	if in.Width == width {
		return
	}
	// Bubbles only adjusts the visible range when the cursor crosses
	// its edge. A width change alone leaves the old range in place.
	pos := in.Position()
	in.Width = width
	in.CursorEnd()
	if pos != in.Position() {
		in.SetCursor(pos)
	}
}

func inputView(in textinput.Model) string {
	if in.Focused() {
		mark := func(s string) string { return cellMark(0) + s }
		in.Cursor.TextStyle = in.Cursor.TextStyle.Transform(mark)
		in.PlaceholderStyle = in.PlaceholderStyle.Transform(mark)
	}
	v := in.View()
	if !in.Focused() || in.Width <= 0 || in.Position() == 0 ||
		ansi.StringWidth(v) <= ansi.StringWidth(in.Prompt)+in.Width+1 {
		return v
	}
	// Bubbles can start its visible range inside a flag. Rebuild the tail
	// from the complete rendered value to preserve graphemes and masking.
	prompt := in.PromptStyle.Render(in.Prompt)
	pos, width := in.Position(), in.Width+1
	in.Width, in.Prompt = 0, ""
	in.CursorEnd()
	if pos != in.Position() {
		return v
	}
	full := in.View()
	cut := ansi.StringWidth(full) - width
	tail := ansi.TruncateLeft(full, cut, "")
	if ansi.StringWidth(tail) > width {
		tail = ansi.TruncateLeft(full, cut+1, "")
	}
	return prompt + tail
}

const borderMark = "\x1b_sxb\x1b\\"

const (
	noWrap  = "\x1b[?7l"
	wrapOn  = "\x1b[?7h"
	syncOn  = "\x1b[?2026h"
	syncOff = "\x1b[?2026l"
)

// cursorOut is the terminal for the program: frames go through with the
// position mark replaced by the cursor.
type cursorOut struct {
	*os.File
	mu    sync.Mutex
	pos   []byte // y, x, shape of the last position mark; nil: hidden
	shape byte   // the shape last sent, '0' the terminal's default
}

func newCursorOut(f *os.File) *cursorOut { return &cursorOut{File: f, shape: '0'} }

func (o *cursorOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := len(p)
	// alternate screen frames start at home (bubbletea's renderer)
	frame := bytes.HasPrefix(p, []byte(ansi.CursorHomePosition))
	if m := posRe.FindSubmatch(p); m != nil {
		o.pos = nil
		if m[1] != nil {
			o.pos = []byte(string(m[1]) + ";" + string(m[2]) + ";" + string(m[3]))
		}
		p = posRe.ReplaceAll(p, nil)
	}
	if frame {
		// With the border in the terminal's last cell, there are no rows
		// below it for Bubble Tea to erase. ED would erase the corner itself.
		if before, after, ok := bytes.Cut(p, []byte(borderMark)); ok {
			p = bytes.Join([][]byte{before, bytes.TrimPrefix(after, []byte(ansi.EraseScreenBelow))}, nil)
		}

		// Autowrap off with every frame (a terminal attached again starts
		// with it on): a line the terminal finds wider than sx does (widths
		// of rare graphemes differ) is cut at the edge instead of wrapping
		// and scrolling the whole screen, the tab bar out of sight.
		//
		// The renderer draws the frame with the terminal's cursor, which
		// would show at the end of each line drawn (the line typed into):
		// the cursor is hidden while drawing, and the frame is one
		// synchronized update for the terminals that support it.
		head := noWrap + syncOn + ansi.HideCursor
		p = append(append([]byte(head), p...), o.cursor()+syncOff...)
	}
	_, err := o.File.Write(p)
	return n, err
}

func (o *cursorOut) cursor() string {
	if o.pos == nil {
		return ""
	}
	f := strings.Split(string(o.pos), ";")
	y, _ := strconv.Atoi(f[0])
	x, _ := strconv.Atoi(f[1])
	s := ""
	// a shape other than the default goes with every frame: a terminal
	// attached again starts with its default
	if sh := f[2][0]; sh != '0' || o.shape != '0' {
		s = "\x1b[" + f[2] + " q"
		o.shape = sh
	}
	return s + ansi.CursorPosition(x+1, y+1) + ansi.ShowCursor
}

// restore gives the terminal autowrap and its default cursor shape back.
func (o *cursorOut) restore() {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, _ = o.File.WriteString(wrapOn)
	if o.shape != '0' {
		_, _ = o.File.WriteString("\x1b[0 q")
		o.shape = '0'
	}
}
