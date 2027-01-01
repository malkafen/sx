package server

import (
	"bytes"
	"io"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/ttyio"
)

type clientScreen struct {
	out      io.Writer
	pending  []byte
	released bool
	state    ansi.State
	message  []byte
}

// An older server may switch screens before asking for the last terminal
// reply. Hold the switch (even across frames) until the input relay stops.
func (s *clientScreen) frame(p []byte) {
	if s.released {
		s.afterRelease(p)
		return
	}
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	reset := []byte(ansi.ResetModeAltScreenSaveCursor)
	if before, after, ok := bytes.Cut(p, reset); ok {
		_, _ = ttyio.Foreground(s.out).Write(before)
		s.released = true
		s.afterRelease(after)
		return
	}
	if i := bytes.LastIndexByte(p, ansi.ESC); i >= 0 && bytes.HasPrefix(reset, p[i:]) {
		s.pending = bytes.Clone(p[i:])
		p = p[:i]
	}
	_, _ = ttyio.Foreground(s.out).Write(p)
}

// Terminal queries still need an answer. Text following the mode changes
// is the child's exit diagnostic and belongs on the main screen.
func (s *clientScreen) afterRelease(p []byte) {
	for len(s.message) == 0 && len(p) > 0 && (s.state != ansi.NormalState || p[0] == ansi.ESC) {
		seq, _, n, state := ansi.DecodeSequence(p, s.state, nil)
		if n == 0 {
			break
		}
		_, _ = ttyio.Foreground(s.out).Write(seq)
		p, s.state = p[n:], state
	}
	if len(s.message)+len(p) > pendingMax {
		_, _ = ttyio.Foreground(s.out).Write(s.message)
		_, _ = ttyio.Foreground(s.out).Write(p)
		s.message = nil
		s.released = false
		return
	}
	s.message = append(s.message, p...)
}

func (s *clientScreen) restore() {
	if len(s.pending) > 0 {
		_, _ = ttyio.Foreground(s.out).Write(s.pending)
	}
	_, _ = io.WriteString(ttyio.Foreground(s.out), modesOff+string(s.message))
}
