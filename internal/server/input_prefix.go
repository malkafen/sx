package server

import (
	"io"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

// A new client cannot complete a paste delimiter begun by another client.
// Keep even a split UTF-8 sequence together: 0x9b is also an 8-bit CSI.
func (i *clientInput) prefix(w io.Writer, p []byte) []byte {
	n := bracket.Tail(p)
	if n == 0 {
		return p
	}
	pos := len(p) - n
	i.pending = bracket.Hold(p[pos:])
	i.hold(w)
	// The attached decoder needs the next byte in the same record to
	// distinguish Alt+[ from CSI. The held CSI already resolves the key.
	const altBracket = "\x1b["
	j := pos - len(altBracket)
	_, ordered := w.(controlInput)
	if ordered && p[pos] == ansi.CSI && j >= 0 && string(p[j:pos]) == altBracket {
		return append(p[:j:j], bracket.Expired(p[j:pos])...)
	}
	return p[:pos]
}

func (i *clientInput) hold(w io.Writer) {
	wait := time.Until(i.pending.Deadline())
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		i.Lock()
		defer i.Unlock()
		if i.timer != timer {
			return
		}
		i.timer = nil
		if key := i.pending.Expire(); len(key) != 0 {
			_, _ = w.Write(key)
		}
	})
	i.timer = timer
}

func (i *clientInput) stopTimer() {
	if i.timer != nil {
		i.timer.Stop()
		i.timer = nil
	}
}
