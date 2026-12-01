package tui

import (
	"io"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
)

// histMax bounds the history of a screen, in lines.
const histMax = 5000

// screen is the virtual terminal of one ssh session: ssh output is drawn
// into a vt emulator, and keys are encoded for its current modes (cursor
// keys, bracketed paste) and sent back to ssh.
//
// Lines scrolled off the top of the main screen are moved from the
// emulator's scrollback into hist after every write. Lines are numbered in
// the order they were added: hist holds added-len(hist) … added-1, and row
// y of the screen is added+y. In scroll mode the view starts at line top,
// so new output does not move what is shown.
type screen struct {
	mu      sync.Mutex
	vt      *vt.Emulator
	q       chan []byte   // encoded input for ssh
	changed chan struct{} // output arrived since the last wait (capacity 1)
	hist    []uv.Line     // ring, the oldest line at head once full
	head    int
	added   int
	scroll  bool
	top     int
}

// newScreen starts reading the emulator's input at once: it answers
// terminal queries while ssh output is written, before connect is called.
func newScreen(w, h int) *screen {
	s := &screen{vt: vt.NewEmulator(max(1, w), max(1, h)),
		q: make(chan []byte, 1024), changed: make(chan struct{}, 1)}
	s.vt.SetScrollbackSize(histMax)
	go func() {
		defer close(s.q)
		buf := make([]byte, 4096)
		for {
			n, err := s.vt.Read(buf)
			if n > 0 {
				s.q <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	return s
}

// Write takes ssh output.
func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	_, _ = s.vt.Write(p)
	s.keep()
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return len(p), nil
}

// connect forwards keys and answers to terminal queries to w (ssh's pty).
func (s *screen) connect(w io.Writer) {
	go func() {
		for b := range s.q {
			_, _ = w.Write(b)
		}
	}()
}

// keep moves the lines the emulator scrolled off into hist. The emulator
// keeps the alternate screen's scrollback apart, so full-screen programs
// add nothing.
func (s *screen) keep() {
	sb := s.vt.Scrollback()
	n := sb.Len()
	for i := range n {
		if len(s.hist) < histMax {
			s.hist = append(s.hist, sb.Line(i))
		} else {
			s.hist[s.head] = sb.Line(i)
			s.head = (s.head + 1) % histMax
		}
	}
	s.added += n
	if n > 0 {
		sb.Clear() // the lines now belong to hist
	}
}

// close stops the input forwarding and drops the history.
func (s *screen) close() {
	_ = s.vt.Close()
	s.mu.Lock()
	s.hist = nil
	s.mu.Unlock()
}

// setScroll enters the scroll mode at the bottom or leaves it.
func (s *screen) setScroll(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on != s.scroll {
		s.scroll, s.top = on, s.added
	}
}

// scrollBy moves the view of the scroll mode n lines back, or forward for
// a negative n.
func (s *screen) scrollBy(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.top -= n
	s.clampTop()
}

func (s *screen) clampTop() { s.top = max(s.added-len(s.hist), min(s.added, s.top)) }

// scrollPos tells whether the scroll mode is on, how many lines the view is
// above the live screen, the lines in history and the page size.
func (s *screen) scrollPos() (on bool, off, n, page int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clampTop()
	return s.scroll, s.added - s.top, len(s.hist), max(1, s.vt.Height()-1)
}

// alt tells whether a full-screen program has switched to the alternate
// screen.
func (s *screen) alt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vt.IsAltScreen()
}

func (s *screen) resize(w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w > 0 && h > 0 && (w != s.vt.Width() || h != s.vt.Height()) {
		s.vt.Resize(w, h)
	}
}

// key sends a key press to ssh.
func (s *screen) key(k tea.KeyMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case k.Paste:
		s.vt.Paste(string(k.Runes))
		return
	case k.Type == tea.KeyRunes:
		t := string(k.Runes)
		if k.Alt {
			t = "\x1b" + t
		}
		s.vt.SendText(t)
		return
	case k.Type >= 0 && k.Type < 32 || k.Type == tea.KeyBackspace:
		t := string(rune(k.Type))
		if k.Alt {
			t = "\x1b" + t
		}
		s.vt.SendText(t)
		return
	}
	if e, ok := uvKeys[k.Type]; ok {
		if k.Alt {
			e.Mod |= uv.ModAlt
		}
		s.vt.SendKey(e)
	}
}

// send writes raw bytes to ssh.
func (s *screen) send(t string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vt.SendText(t)
}

// lines renders the screen; with cursor the cursor cell is reversed. In
// scroll mode it shows history and screen from line top.
func (s *screen) lines(cursor bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, h := s.vt.Width(), s.vt.Height()
	if s.scroll {
		return s.histLines(w, h)
	}
	pos := s.vt.CursorPosition()
	cursor = cursor && !s.vt.CursorHidden()
	out := make([]string, h)
	line := make(uv.Line, w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			line[x] = uv.Cell{}
			if c := s.vt.CellAt(x, y); c != nil {
				line[x] = *c
			}
		}
		if cursor && pos.Y == y && pos.X >= 0 && pos.X < w {
			c := &line[pos.X]
			if c.Content == "" {
				c.Content, c.Width = " ", 1
			}
			c.Style.Attrs ^= uv.AttrReverse
		}
		out[y] = line.Render()
	}
	return out
}

func (s *screen) histLines(w, h int) []string {
	s.clampTop()
	out := make([]string, h)
	line := make(uv.Line, w)
	for y := range h {
		i := s.top + y
		var src uv.Line
		if i < s.added {
			src = s.hist[(s.head+i-(s.added-len(s.hist)))%len(s.hist)]
		}
		for x := range w {
			line[x] = uv.Cell{}
			switch {
			case i >= s.added:
				if c := s.vt.CellAt(x, i-s.added); c != nil {
					line[x] = *c
				}
			case x < len(src):
				line[x] = src[x]
				if line[x].Width > 1 && x+line[x].Width > w { // clipped wide character
					line[x] = uv.EmptyCell
				}
			}
		}
		out[y] = line.Render()
	}
	return out
}

// uvKeys maps the bubbletea keys that are not plain characters.
var uvKeys = map[tea.KeyType]uv.KeyPressEvent{
	tea.KeyUp:             {Code: uv.KeyUp},
	tea.KeyDown:           {Code: uv.KeyDown},
	tea.KeyRight:          {Code: uv.KeyRight},
	tea.KeyLeft:           {Code: uv.KeyLeft},
	tea.KeyShiftTab:       {Code: uv.KeyTab, Mod: uv.ModShift},
	tea.KeyHome:           {Code: uv.KeyHome},
	tea.KeyEnd:            {Code: uv.KeyEnd},
	tea.KeyPgUp:           {Code: uv.KeyPgUp},
	tea.KeyPgDown:         {Code: uv.KeyPgDown},
	tea.KeyCtrlPgUp:       {Code: uv.KeyPgUp, Mod: uv.ModCtrl},
	tea.KeyCtrlPgDown:     {Code: uv.KeyPgDown, Mod: uv.ModCtrl},
	tea.KeyDelete:         {Code: uv.KeyDelete},
	tea.KeyInsert:         {Code: uv.KeyInsert},
	tea.KeySpace:          {Code: uv.KeySpace, Text: " "},
	tea.KeyCtrlUp:         {Code: uv.KeyUp, Mod: uv.ModCtrl},
	tea.KeyCtrlDown:       {Code: uv.KeyDown, Mod: uv.ModCtrl},
	tea.KeyCtrlRight:      {Code: uv.KeyRight, Mod: uv.ModCtrl},
	tea.KeyCtrlLeft:       {Code: uv.KeyLeft, Mod: uv.ModCtrl},
	tea.KeyCtrlHome:       {Code: uv.KeyHome, Mod: uv.ModCtrl},
	tea.KeyCtrlEnd:        {Code: uv.KeyEnd, Mod: uv.ModCtrl},
	tea.KeyShiftUp:        {Code: uv.KeyUp, Mod: uv.ModShift},
	tea.KeyShiftDown:      {Code: uv.KeyDown, Mod: uv.ModShift},
	tea.KeyShiftRight:     {Code: uv.KeyRight, Mod: uv.ModShift},
	tea.KeyShiftLeft:      {Code: uv.KeyLeft, Mod: uv.ModShift},
	tea.KeyShiftHome:      {Code: uv.KeyHome, Mod: uv.ModShift},
	tea.KeyShiftEnd:       {Code: uv.KeyEnd, Mod: uv.ModShift},
	tea.KeyCtrlShiftUp:    {Code: uv.KeyUp, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftDown:  {Code: uv.KeyDown, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftLeft:  {Code: uv.KeyLeft, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftRight: {Code: uv.KeyRight, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftHome:  {Code: uv.KeyHome, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftEnd:   {Code: uv.KeyEnd, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyF1:             {Code: uv.KeyF1},
	tea.KeyF2:             {Code: uv.KeyF2},
	tea.KeyF3:             {Code: uv.KeyF3},
	tea.KeyF4:             {Code: uv.KeyF4},
	tea.KeyF5:             {Code: uv.KeyF5},
	tea.KeyF6:             {Code: uv.KeyF6},
	tea.KeyF7:             {Code: uv.KeyF7},
	tea.KeyF8:             {Code: uv.KeyF8},
	tea.KeyF9:             {Code: uv.KeyF9},
	tea.KeyF10:            {Code: uv.KeyF10},
	tea.KeyF11:            {Code: uv.KeyF11},
	tea.KeyF12:            {Code: uv.KeyF12},
}
