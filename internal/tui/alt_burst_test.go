package tui

import (
	"strings"
	"testing"
)

func TestAltBurst(t *testing.T) {
	for _, raw := range []string{"\x1bOfoo\r", "\x1bO99", "\x1bO界"} {
		checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
	}
}

func TestAltInterruptBeforePaste(t *testing.T) {
	for _, key := range "]PX^_O" {
		for _, text := range []string{"", "x", "a=b", "1"} {
			prefix := "\x1b" + string(key) + text + "\x03"
			t.Run(prefix, func(t *testing.T) {
				raw := prefix + controlPaste + "\r"
				for cut := 0; cut <= len(prefix); cut++ {
					m := loginInput(t, inputRecord("queued")+inputRecord(raw[:cut])+inputRecord(raw[cut:]))
					if !m.conn.aborted {
						t.Errorf("login still active after %q split at %d", prefix, cut)
						break
					}
				}
			})
		}
	}
}

func TestAltBurstNavigation(t *testing.T) {
	for _, key := range "]PX^_" {
		for _, nav := range []string{"\x1b[D", "\x1bOP", "\x1b[3~"} {
			raw := "\x1b" + string(key) + "abc" + nav
			t.Run(raw, func(t *testing.T) {
				for cut := 0; cut <= 5; cut++ {
					checkLoginReplay(t, loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:])), raw)
				}
			})
		}
	}
}

func TestAltBurstBuffered(t *testing.T) {
	prefix := "\x1b_" + strings.Repeat("abc", 100)
	r := new(pasteReader)
	r.encode(nil, []byte(prefix))
	buf := make([]byte, 128)
	want := "\x1b\x1b[95;3u" + prefix[2:] + "\x1b[D"
	n := r.deliver(buf, r.encode(buf[:0], []byte("\x1b[D")))
	got := string(buf[:n])
	for len(r.buffered) > 0 {
		n, err := r.Read(buf)
		if err != nil || n == 0 || n > len(buf) {
			t.Fatalf("bad buffered read: %d, %v", n, err)
		}
		got += string(buf[:n])
	}
	if got != want {
		t.Error("interrupted input truncated across reads")
	}
}
