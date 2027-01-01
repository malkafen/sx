package tui

import (
	"bufio"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/ttyio"
)

func terminalSize(f *os.File) (tea.WindowSizeMsg, bool) {
	w, h, err := term.GetSize(int(f.Fd()))
	return tea.WindowSizeMsg{Width: w, Height: h}, err == nil && w > 0 && h > 0
}

// Bubble Tea renders before processing messages. The server sets the PTY
// size before its first control record, which readControl still needs.
func (m *model) prepareTerminal(f *os.File) (io.Reader, error) {
	var control io.Reader
	if m.control != nil {
		r := bufio.NewReader(m.control)
		if _, err := r.Peek(1); err != nil {
			return nil, err
		}
		control = r
	}
	if size, ok := terminalSize(f); ok {
		m.resizeWindow(size)
	}
	return control, nil
}

type attachSizeMsg attachedMsg

// Bubble Tea queues its initial size asynchronously before listening for
// SIGWINCH. Check the PTY on the event loop before the renderer sees it.
func (o *terminalOutput) filterTerminal(m tea.Model, msg tea.Msg) tea.Msg {
	switch msg := msg.(type) {
	case tea.QuitMsg:
		// Bubble Tea v2 calls View once more after quitting. Keep the
		// last frame so a redraw cannot print a panic to another job's tty.
		if state, ok := m.(*model); ok && ttyio.Background(int(o.Fd())) && ttyio.Background(int(os.Stderr.Fd())) {
			state.holdFrame(nil)
		}
	case attachSizeMsg:
		// Authentication can finish before the subsequent mode replay.
		if state, ok := m.(*model); ok {
			state.claimClient(msg.id)
		}
		if size, ok := terminalSize(o.File); ok {
			return size
		}
		return nil
	case tea.WindowSizeMsg:
		if size, ok := terminalSize(o.File); ok {
			return size
		}
	}
	return o.clientModes(m, msg)
}
