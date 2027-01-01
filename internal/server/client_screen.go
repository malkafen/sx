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
	query    terminalQueries
}

// An older server may switch screens before asking for the last terminal
// reply. Hold the switch (even across frames) until the input relay stops.
func (s *clientScreen) frame(p []byte) {
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	if i := bytes.LastIndexByte(p, ansi.ESC); i >= 0 && partialMode(p[i:]) {
		s.pending = bytes.Clone(p[i:])
		p = p[:i]
	}
	if s.released {
		s.afterRelease(p)
		return
	}
	reset := []byte(ansi.ResetModeAltScreenSaveCursor)
	if before, after, ok := bytes.Cut(p, reset); ok {
		s.query.write(before, ttyio.Foreground(s.out))
		s.released = true
		s.afterRelease(after)
		return
	}
	s.query.write(p, ttyio.Foreground(s.out))
}

func partialMode(tail []byte) bool {
	for _, mode := range []string{ansi.ResetModeAltScreenSaveCursor, ansi.RequestModeSynchronizedOutput, "\x1b[0c"} {
		if len(tail) < len(mode) && bytes.HasPrefix([]byte(mode), tail) {
			return true
		}
	}
	return false
}

// Terminal queries still need an answer. Text following the mode changes
// is the child's exit diagnostic and belongs on the main screen.
func (s *clientScreen) afterRelease(p []byte) {
	for len(s.message) == 0 && len(p) > 0 && (s.state != ansi.NormalState || p[0] == ansi.ESC) {
		seq, _, n, state := ansi.DecodeSequence(p, s.state, nil)
		if n == 0 {
			break
		}
		s.query.write(seq, ttyio.Foreground(s.out))
		p, s.state = p[n:], state
	}
	if len(s.message)+len(p) > pendingMax {
		_, _ = ttyio.Foreground(s.out).Write(s.message)
		s.query.write(p, ttyio.Foreground(s.out))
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
