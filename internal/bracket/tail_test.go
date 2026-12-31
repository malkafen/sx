package bracket

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestExplicitEscapeGaps(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := Hold([]byte(Escape[:1]))
		for j := 1; j < len(Escape); j++ {
			time.Sleep(200 * time.Millisecond)
			data := p.Resume([]byte{Escape[j]})
			if j < len(Escape)-1 && len(data) != 0 {
				t.Fatalf("released partial report at byte %d", j)
			}
			if j == len(Escape)-1 && string(data) != Escape {
				t.Fatal("lost explicit Escape")
			}
		}
		if !p.Deadline().IsZero() || len(p.Expire()) > 0 {
			t.Fatal("resolved Escape left pending")
		}
	})
}

func TestInterruptedPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct{ first, next, want string }{
			{"\x1b", "\x1b", Escape + "\x1b"},
			{"\x1b[", "\x1b", "\x1b[91;3u\x1b"},
			{"\x1b[27", "\x1b", "\x1b"},
			{"\x1b[20", "\x1b", "\x1b"},
			{"\x1b", "\x03", "\x1b\x03"},
			{"\x1b[27", "x", "\x1b[27x"},
		} {
			p := Hold([]byte(tc.first))
			if got := p.Resume([]byte(tc.next)); string(got) != tc.want {
				t.Errorf("unexpected result for prefix of length %d", len(tc.first))
			}
			if !p.Deadline().IsZero() || len(p.Expire()) != 0 {
				t.Error("resolved key replayed")
			}
		}
	})
}
