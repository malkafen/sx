package server

import (
	"io"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

// Writes to the pty can block until the TUI drains its output. Serialize
// them with takeovers without holding the output lock.
type clientInput struct {
	sync.Mutex
	marker   bracket.Marker
	pending  bracket.Prefix
	body     []byte
	timer    *time.Timer
	overflow bool
}

func (i *clientInput) clear() bool {
	i.stopTimer()
	i.marker = bracket.Marker{}
	i.pending = bracket.Prefix{}
	open := i.body != nil
	i.body, i.overflow = nil, false
	return open
}

// A raw terminal needs the closing delimiter before the next client types.
func (i *clientInput) reset(w io.Writer) error {
	if !i.clear() {
		return nil
	}
	_, err := io.WriteString(w, ansi.BracketedPasteEnd)
	return err
}

func (i *clientInput) write(w io.Writer, p []byte) error {
	i.stopTimer()
	p = i.pending.Resume(p)
	if !i.pending.Deadline().IsZero() {
		i.hold(w)
		return nil
	}
	for len(p) > 0 {
		var err error
		if i.body != nil {
			p, err = i.collect(w, p)
		} else {
			p, err = i.start(w, p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (i *clientInput) start(w io.Writer, p []byte) ([]byte, error) {
	for j, b := range p {
		if i.marker.Interrupted(p, j) {
			n := j - i.marker.Pending()
			i.marker = bracket.Marker{}
			key := bracket.Expired(p[n:j])
			_, err := w.Write(append(p[:n:n], key...))
			return p[j:], err
		}
		if i.marker.Feed(b, false) > 0 {
			i.body = []byte{}
			_, err := w.Write(p[:j+1])
			return p[j+1:], err
		}
	}
	i.marker = bracket.Marker{}
	p = i.prefix(w, p)
	i.pending.AllowLegacyAlt()
	if len(p) == 0 {
		return nil, nil
	}
	_, err := w.Write(p)
	return nil, err
}

const pasteLimit = 16 << 20

func (i *clientInput) collect(w io.Writer, p []byte) ([]byte, error) {
	for j, b := range p {
		if i.marker.Feed(b, true) == 0 {
			continue
		}
		i.appendBody(p[:j+1])
		body, overflow := i.body, i.overflow
		i.body, i.overflow = nil, false
		if overflow {
			return p[j+1:], discardPaste(w)
		}
		_, err := w.Write(body)
		return p[j+1:], err
	}
	i.appendBody(p)
	return nil, nil
}

func (i *clientInput) appendBody(p []byte) {
	if i.overflow || len(i.body)+len(p) > pasteLimit {
		i.overflow = true
		i.body = []byte{}
		return
	}
	i.body = append(i.body, p...)
}
