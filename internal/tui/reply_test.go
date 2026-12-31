package tui

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestLegacyAltFollowedByText(t *testing.T) {
	for _, intro := range []string{"a", "b", "x", "!", "Z", "]", "_", "^", "P", "X", "é", "界", "."} {
		for _, text := range []string{"x", "abc", "foo.bar", "42", "a-b", "界", "a b", "abc\r"} {
			t.Run(intro+"/"+text, func(t *testing.T) {
				raw := "\x1b" + intro + text
				checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
			})
		}
	}
}

func TestSplitTerminalReport(t *testing.T) {
	for _, report := range []string{
		"\x1b[?2026;2$y", "\x1b[?2027;1$y", "\x1b[?1;2c", "\x1b[>0;276;0c", "\x1b[?15;2R", "\x1b[>4;2m",
	} {
		for cut := 1; cut < len(report); cut++ {
			wire := readDelayed(t, report[:cut], 23*time.Millisecond, report[cut:])
			events := legacyEvents(t, strings.NewReader(wire))
			first := <-events
			if _, key := first.(uv.KeyPressEvent); key || len(events) != 0 || wire != report {
				t.Fatalf("report split at %d turned into input %q", cut, wire)
			}
		}
	}
}

func TestShutdownReplyRead(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	defer r.quitting.Store(true)
	read := func() error {
		var buf [4096]byte
		for {
			n, err := r.Read(buf[:])
			if n > 0 || err != nil || r.quitting.Load() {
				return err
			}
		}
	}
	first, drain := make(chan error, 1), make(chan error, 1)
	go func() { first <- read() }()
	waitForReader(t, &r)
	r.quitting.Store(true)
	go func() { drain <- read() }()
	select {
	case err := <-drain:
		t.Fatalf("drain ended before the reply: %v", err)
	case <-time.After(15 * time.Millisecond):
	}
	writeInput(t, wr, "\x1b[?1;2c")
	wr.Close()
	for _, done := range []chan error{first, drain} {
		select {
		case err := <-done:
			if err != nil && err != io.EOF {
				t.Fatal(err)
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("shutdown read did not finish")
		}
	}
}

func waitForReader(t *testing.T, r *pasteReader) {
	t.Helper()
	deadline := time.Now().Add(500 * time.Millisecond)
	for r.reading.TryLock() {
		r.reading.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("read did not start")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLegacyAltInterrupt(t *testing.T) {
	for _, intro := range []string{"]", "X", "^", "P", "_"} {
		for _, text := range []string{"x", "1", "x-", "a:b", "a=b", "a;b", "a|b", "a:b;c|d=e", "Go", "x\x7f"} {
			t.Run(intro+"/"+text, func(t *testing.T) {
				raw := "\x1b" + intro + text
				m := loginInput(t, inputRecord("queued")+inputRecord(raw+"\x03"))
				if !m.conn.aborted || len(m.conn.typed) != 0 || m.conn.typedBytes != 0 {
					t.Fatal("interrupt did not cancel login and clear its input")
				}
				checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
			})
		}
	}
}

func TestQuitLeavesNextLine(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	done := make(chan int, 1)
	go func() {
		var buf [4096]byte
		n, _ := r.Read(buf[:])
		done <- n
	}()
	waitForReader(t, &r)
	r.quitting.Store(true)
	writeInput(t, wr, "next\n")
	wr.Close()
	if n := <-done; n != 0 {
		t.Fatalf("consumed %d bytes after exit", n)
	}
	if got, err := io.ReadAll(rd); err != nil || string(got) != "next\n" {
		t.Fatal("next line lost")
	}
}
