package server

import (
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestSyncModeReports(t *testing.T) {
	for _, raw := range []string{"\x1b[?2026;0$y", "\x9b?2026;1$y", "\x1b[?2026;2$y", "\x1b[?2026;3$y", "\x9b?2026;4$y"} {
		var q terminalQueries
		q.write([]byte(ansi.RequestModeSynchronizedOutput), io.Discard)
		q.observe([]byte("\x1b[?2027;2$y\x1b[?2026;9$y\x1b[?2026h"))
		for i := range len(raw) {
			if q.mode.pending.Load() == 0 {
				t.Fatalf("accepted a partial reply before byte %d of %q", i, raw)
			}
			q.observe([]byte{raw[i]})
		}
		if q.mode.pending.Load() != 0 {
			t.Errorf("ignored complete report %q", raw)
		}
	}
}

func TestSyncQueryFragments(t *testing.T) {
	const report = "\x1b[?2026;2$y"
	for _, literal := range []string{
		"Л?2026;2$y", "ě?2026;2$y",
		ansi.BracketedPasteStart + report + ansi.BracketedPasteEnd,
		"\x9b200~\x9b?2026;2$y\x9b201~",
		"\x1b[0200;1~\x9b201~" + report + ansi.BracketedPasteEnd,
	} {
		for cut := 0; cut < len(literal); cut++ {
			var q terminalQueries
			q.observe([]byte(literal[:cut]))
			q.write([]byte(ansi.RequestModeSynchronizedOutput), io.Discard)
			for i := cut; i < len(literal); i++ {
				q.observe([]byte{literal[i]})
			}
			if q.mode.pending.Load() == 0 {
				t.Fatalf("accepted %q as a reply after byte %d", literal, cut)
			}
			q.observe([]byte(report))
			if q.mode.pending.Load() != 0 {
				t.Fatalf("missed reply after %q at byte %d", literal, cut)
			}
		}
	}
}

func TestSyncQueryBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q terminalQueries
		q.write([]byte(ansi.RequestModeSynchronizedOutput), io.Discard)
		start := time.Now()
		if ms := q.pollMillis(start); ms != 500 {
			t.Fatalf("initial timeout: %d", ms)
		}
		time.Sleep(499 * time.Millisecond)
		if ms := q.pollMillis(start); ms != 1 {
			t.Fatalf("remaining timeout: %d", ms)
		}
		time.Sleep(time.Millisecond)
		if ms := q.pollMillis(start); ms != 0 {
			t.Fatalf("expired timeout: %d", ms)
		}
		time.Sleep(500 * time.Millisecond)
		if ms := q.pollMillis(time.Now()); ms != 0 {
			t.Fatalf("stale query left %d ms", ms)
		}
		const reply = "\x1b[?2026;2$y"
		for cut := 0; cut <= len(reply); cut++ {
			var split terminalQueries
			split.write([]byte(ansi.RequestModeSynchronizedOutput), io.Discard)
			split.observe([]byte(reply[:cut]))
			detach := time.Now()
			if cut < len(reply) {
				if ms := split.pollMillis(detach); ms != 500 {
					t.Fatalf("partial reply at %d: %d ms", cut, ms)
				}
				split.observe([]byte(reply[cut:]))
			}
			if ms := split.pollMillis(detach); ms != 0 {
				t.Fatalf("complete reply split at %d left %d ms", cut, ms)
			}
		}
	})
}

func TestNormalExitDoesNotDrainTwice(t *testing.T) {
	client, peer := terminalPair(t)
	f := newFrameConn(peer)
	if err := f.send(fData, []byte(ansi.RequestModeSynchronizedOutput+ansi.RequestPrimaryDeviceAttributes)); err != nil {
		t.Fatal(err)
	}
	if err := f.send(fExit, make([]byte, 4)); err != nil {
		t.Fatal(err)
	}
	s := clientScreen{out: io.Discard}
	if _, err := newFrameConn(client).receiveOutput(&s); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s.query.mode.sent = start.Add(-600 * time.Millisecond)
	s.query.devices.sent = start.Add(-500 * time.Millisecond)
	if ms := s.query.pollMillis(start); ms != 0 {
		t.Fatalf("normal exit left %d ms", ms)
	}
}

func TestDeviceQueryBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q terminalQueries
		q.write([]byte(ansi.RequestModeSynchronizedOutput+ansi.RequestPrimaryDeviceAttributes), io.Discard)
		start := time.Now()
		time.Sleep(300 * time.Millisecond)
		q.observe([]byte("\x1b[?2026;2$y\x1b[?1;"))
		if ms := q.pollMillis(start); ms != 200 {
			t.Fatalf("second reply budget: %d", ms)
		}
		q.observe([]byte("2c"))
		if ms := q.pollMillis(start); ms != 0 {
			t.Fatalf("completed DA1 left %d ms", ms)
		}
	})
}

type slowQueryWriter struct{}

func (slowQueryWriter) Write(p []byte) (int, error) {
	time.Sleep(2 * time.Second)
	return len(p), nil
}

func TestSlowQueryWrite(t *testing.T) {
	const mode = ansi.RequestModeSynchronizedOutput
	const device = ansi.RequestPrimaryDeviceAttributes
	for _, query := range []string{mode, device, mode + device} {
		t.Run(query, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				screen := clientScreen{out: slowQueryWriter{}}
				screen.frame([]byte(query))
				screen.query.completed = true
				if ms := screen.query.pollMillis(time.Now()); ms != 500 {
					t.Fatalf("freshly written %q left %d ms", query, ms)
				}
				time.Sleep(300 * time.Millisecond)
				if ms := screen.query.pollMillis(time.Now()); ms != 200 {
					t.Fatalf("after 300 ms %q left %d ms", query, ms)
				}
				if query == mode+device {
					screen.query.observe([]byte("\x1b[?1;2c"))
					if ms := screen.query.pollMillis(time.Now()); ms != 200 {
						t.Fatalf("a pending mode report left %d ms", ms)
					}
					screen.query.observe([]byte("\x1b[?2026;2$y"))
					if ms := screen.query.pollMillis(time.Now()); ms != 0 {
						t.Fatalf("answered queries left %d ms", ms)
					}
				}
			})
		})
	}
}

type queryWriter func([]byte) (int, error)

func (w queryWriter) Write(p []byte) (int, error) { return w(p) }

func TestReportDelivery(t *testing.T) {
	const da = ansi.RequestPrimaryDeviceAttributes
	const mode = ansi.RequestModeSynchronizedOutput
	t.Run("blocked after DA1", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := clientScreen{out: queryWriter(func(p []byte) (int, error) {
				if string(p) != da {
					time.Sleep(600 * time.Millisecond)
				}
				return len(p), nil
			})}
			s.frame([]byte(ansi.ResetModeAltScreenSaveCursor + da + "\x1b[?25h"))
			start := time.Now()
			if ms := s.query.pollMillis(start); ms != 500 {
				t.Fatalf("abnormal exit left %d ms", ms)
			}
			s.query.completed = true
			if ms := s.query.pollMillis(start); ms != 0 {
				t.Fatalf("successful exit left %d ms after a later blocked write", ms)
			}
		})
	})
	for _, n := range []int{0, len(mode) - 1, len(mode), len(mode) + len(da) - 1, len(mode) + len(da)} {
		s := clientScreen{out: queryWriter(func(p []byte) (int, error) {
			if n < len(p) {
				return n, io.ErrShortWrite
			}
			return n, nil
		})}
		s.frame([]byte(mode + da))
		m, d := s.query.mode.pending.Load(), s.query.devices.pending.Load()
		if (m == 1) != (n >= len(mode)) || (d == 1) != (n >= len(mode)+len(da)) {
			t.Errorf("wrote %d bytes, pending mode=%d DA1=%d", n, m, d)
		}
	}
}
