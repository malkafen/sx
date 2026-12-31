package server

import (
	"encoding/hex"
	"io"

	"github.com/charmbracelet/x/ansi"
)

// Only the sx child understands input records. Other pty programs read stdin.
func (s *server) inputWriter() io.Writer {
	if s.ordered {
		return controlInput{s.ctl}
	}
	return s.pty
}

type controlInput struct{ dst io.Writer }

// The opener is already on the ordered stream. A synthetic closing marker
// would let the child replay a partial command as if the paste were empty.
func (s *server) resetInput() error {
	if !s.ordered {
		return s.input.reset(s.pty)
	}
	if !s.input.clear() {
		return nil
	}
	_, err := io.WriteString(s.ctl, CtlPasteCanceled+"\n")
	return err
}

func discardPaste(w io.Writer) error {
	if c, ok := w.(controlInput); ok {
		_, err := io.WriteString(c.dst, CtlPasteOverflow+"\n")
		return err
	}
	_, err := io.WriteString(w, ansi.BracketedPasteEnd)
	return err
}

func (c controlInput) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n := min(len(p), (64*1024-len(CtlInput)-1)/2)
		line := hex.AppendEncode([]byte(CtlInput), p[:n])
		if _, err := c.dst.Write(append(line, '\n')); err != nil {
			return total, err
		}
		total += n
		p = p[n:]
	}
	return total, nil
}
