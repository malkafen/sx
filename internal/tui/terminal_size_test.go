package tui

import (
	"bytes"
	"context"
	"io"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/creack/pty"
)

func TestAttachedTerminalSize(t *testing.T) {
	setup(t, "lab")
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := pty.Setsize(master, &pty.Winsize{Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	early, ok := terminalSize(tty)
	if !ok {
		t.Fatal("missing initial PTY size")
	}
	if err := pty.Setsize(master, &pty.Winsize{Cols: 120, Rows: 36}); err != nil {
		t.Fatal(err)
	}
	control := bytes.NewBufferString("attached 1\n")
	m := New(Options{Tenant: "lab", Control: control}).(*model)
	defer m.shutdown()
	r, err := m.prepareTerminal(tty)
	if err != nil || !m.sized || m.w != 120 || m.h != 36 {
		t.Fatalf("before first frame: %dx%d, error %v", m.w, m.h, err)
	}

	out := &terminalOutput{File: tty}
	checkAttachSize(t, m, out, r, early)
}

func checkAttachSize(t *testing.T, m *model, out *terminalOutput, r io.Reader, early tea.WindowSizeMsg) {
	t.Helper()
	m.resizeWindow(early)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithWindowSize(80, 24), tea.WithoutRenderer(), tea.WithoutSignalHandler(),
		tea.WithFilter(func(model tea.Model, msg tea.Msg) tea.Msg {
			if _, ok := msg.(attachedMsg); ok && (m.w != 120 || m.h != 36) {
				t.Errorf("at attachment: %dx%d", m.w, m.h)
			}
			return out.filterTerminal(model, msg)
		}))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	readControl(r, p)
	p.Send(early)
	p.Quit()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if m.ownerID != 1 || !out.replay || m.w != 120 || m.h != 36 {
		t.Fatalf("after stale resize: owner %d, replay %t, size %dx%d", m.ownerID, out.replay, m.w, m.h)
	}
}

func TestSyntheticWindowSize(t *testing.T) {
	var out terminalOutput
	size := tea.WindowSizeMsg{Width: 110, Height: 30}
	if out.filterTerminal(nil, size) != size || out.filterTerminal(nil, attachSizeMsg{}) != nil {
		t.Fatal("synthetic window size changed without a terminal")
	}
}

func TestClosedControlBeforeFirstFrame(t *testing.T) {
	m := &model{control: &bytes.Buffer{}}
	if _, err := m.prepareTerminal(nil); err != io.EOF || m.sized {
		t.Fatalf("closed control: sized %t, error %v", m.sized, err)
	}
}

func TestStandaloneTerminalSize(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := pty.Setsize(master, &pty.Winsize{Cols: 120, Rows: 36}); err != nil {
		t.Fatal(err)
	}
	o := &terminalOutput{File: tty}
	want := tea.WindowSizeMsg{Width: 120, Height: 36}
	for _, msg := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, want} {
		if got := o.filterTerminal(nil, msg); got != want {
			t.Fatalf("window size %v, want current size %v", got, want)
		}
	}
}
