package bracket

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestAltUnicodeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		partial := "🙂"[:3]
		start := time.Now()
		p := Hold([]byte("\x1b"))
		for j, b := range []byte(partial) {
			time.Sleep(5 * time.Millisecond)
			if got := p.Resume([]byte{b}); len(got) != 0 {
				t.Fatalf("released partial key at byte %d", j)
			}
			if !p.Deadline().Equal(start.Add(JoinWait)) {
				t.Fatal("partial key changed the UTF-8 deadline")
			}
		}
		time.Sleep(time.Until(p.Deadline()))
		if got := p.Resume([]byte("x")); string(got) != Escape+partial+"x" {
			t.Fatal("expired Alt lost Escape or truncated text")
		}
		if !p.Deadline().IsZero() {
			t.Fatal("expired Alt left pending input")
		}
	})
}
