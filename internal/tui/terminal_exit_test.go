package tui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
)

func terminalUntil(t *testing.T, f *os.File, text string) string {
	t.Helper()
	return readThrough(t, f, text, "")
}

func readThrough(t *testing.T, f *os.File, text, prefix string) string {
	t.Helper()
	if strings.Contains(prefix, text) {
		return prefix
	}
	var b strings.Builder
	b.WriteString(prefix)
	var buf [4096]byte
	poll := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLIN}}
	for end := time.Now().Add(waitLimit); time.Now().Before(end); {
		n, err := unix.Poll(poll, 100)
		if err == unix.EINTR || n == 0 {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		n, err = f.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		b.Write(buf[:n])
		if strings.Contains(b.String(), text) {
			return b.String()
		}
	}
	t.Fatalf("missing %q in %q", text, b.String())
	return ""
}

func TestSplitShutdownReply(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	r.quitting.Store(true)
	var buf [4096]byte
	for _, fragment := range []string{"\x1b[?2026;", "2$y\x1b[?1;", "2c"} {
		writeInput(t, wr, fragment)
		n, err := r.Read(buf[:])
		if err != nil || string(buf[:n]) != fragment {
			t.Fatalf("reply fragment %q became %q, %v", fragment, buf[:n], err)
		}
	}
}

func TestRestoreWaitsForTerminalReader(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	r.reading.Lock()
	r.quitting.Store(true)
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		close(started)
		// Bubble Tea skips the reply drain when no query is outstanding.
		r.Fd()
		close(done)
	}()
	<-started
	select {
	case <-done:
		t.Error("restored the terminal before the pending read returned")
	case <-time.After(30 * time.Millisecond):
	}
	r.reading.Unlock()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("terminal restoration blocked")
	}
	if !r.stopped {
		t.Fatal("reader can restart after terminal restoration")
	}
}

func TestRestoreAfterInputFailure(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	wr.Close()
	r := pasteReader{File: rd}
	var buf [4096]byte
	if n, err := r.Read(buf[:]); n != 0 || err == nil {
		t.Fatalf("expected input error, got %d, %v", n, err)
	}
	// A failed event loop has no QuitMsg.
	r.Fd()
	if !r.stopped {
		t.Fatal("input still active at terminal restoration")
	}
}

type interruptAfterKey struct{}

func (interruptAfterKey) Init() tea.Cmd { return nil }

func (m interruptAfterKey) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return m, tea.Interrupt
	}
	return m, nil
}

func (interruptAfterKey) View() tea.View {
	view := tea.NewView("no hosts yet")
	view.AltScreen = true
	return view
}

func runInterruptedTUI(t *testing.T, mode string) {
	in := &pasteReader{File: os.Stdin, prepare: true}
	out := &terminalOutput{File: os.Stdout}
	var model tea.Model = interruptAfterKey{}
	want := tea.ErrInterrupted
	switch mode {
	case "immediate":
		model = firstInterrupt{}
	case "panic view":
		model = &panicAtQuit{input: in}
		want = tea.ErrProgramPanic
	case "panic":
		model = panicAfterKey{}
		want = tea.ErrProgramPanic
	}
	p := newProgram(model, in, out)
	defer out.restore()
	defer in.stop()
	if _, err := p.Run(); !errors.Is(err, want) {
		t.Fatalf("interrupt: %v", err)
	}
}

type firstInterrupt struct{ exitOnStart }

func (firstInterrupt) Init() tea.Cmd { return tea.Interrupt }

type panicAfterKey struct{ interruptAfterKey }

func (m panicAfterKey) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		panic("test renderer failure")
	}
	return m, nil
}

func checkInterruptedBeforeFrame(t *testing.T, master, tty *os.File, wait func()) {
	t.Helper()
	terminalUntil(t, master, ansi.RequestPrimaryDeviceAttributes)
	time.Sleep(50 * time.Millisecond)
	writeInput(t, master, "\x1b[?2026;2$y\x1b[?1;2c")
	wait()
	writeInput(t, master, "next\n")
	if got := terminalUntil(t, tty, "\n"); got != "next\n" {
		t.Errorf("shell input: %q", got)
	}
}

type panicAtQuit struct {
	interruptAfterKey
	input *pasteReader
}

func (m *panicAtQuit) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return m, tea.Quit
	}
	return m, nil
}

func (m *panicAtQuit) View() tea.View {
	if m.input.quitting.Load() {
		panic("test renderer failure")
	}
	return m.interruptAfterKey.View()
}
