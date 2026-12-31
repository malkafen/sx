package server

import (
	"io"
	"time"

	"github.com/malkafen/sx/internal/bracket"
)

// A new client cannot complete a paste delimiter begun by another client.
// Keep even a split UTF-8 sequence together: 0x9b is also an 8-bit CSI.
func (i *clientInput) prefix(w io.Writer, p []byte) []byte {
	n := bracket.Tail(p)
	if n == 0 {
		return p
	}
	i.pending = bracket.Hold(p[len(p)-n:])
	i.hold(w)
	return p[:len(p)-n]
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
