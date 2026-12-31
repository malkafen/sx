package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

func checkEscapeEvents(t *testing.T, data string, count int) {
	t.Helper()
	events := make(chan uv.Event, len(data)+1)
	reader := uv.NewTerminalReader(strings.NewReader(data), "xterm")
	if err := reader.StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	if len(events) != count {
		t.Fatalf("decoded %d events, want %d", len(events), count)
	}
	for event := range events {
		key, ok := event.(uv.KeyPressEvent)
		if !ok || key.Code != uv.KeyEscape || key.Mod != 0 {
			t.Fatalf("expected unmodified Escape, got %T", event)
		}
	}
}

func TestAdjacentEscapeReports(t *testing.T) {
	const esc = bracket.Escape
	for _, data := range []string{"\x1b\x1b", "\x1b" + esc, esc + "\x1b", esc + esc} {
		checkEscapeEvents(t, readTerminal(t, data), 2)
	}
	checkEscapeEvents(t, readDelayed(t, "\x1b", 5*time.Millisecond, "\x1b"), 2)
	for cut := 1; cut < len(esc); cut++ {
		checkEscapeEvents(t, readDelayed(t, esc[:cut], 23*time.Millisecond, esc[cut:]), 1)
	}
}

func terminalEvents(t *testing.T) (*os.File, <-chan uv.Event) {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rd.Close() })
	t.Cleanup(func() { wr.Close() })
	r := &pasteReader{File: rd}
	cr, err := uv.NewCancelReader(r)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	events := make(chan uv.Event, 32)
	done := make(chan error, 1)
	go func() { done <- uv.NewTerminalReader(cr, "xterm").StreamEvents(ctx, events) }()
	t.Cleanup(func() {
		defer cr.Close()
		r.quitting.Store(true)
		cancel()
		cr.Cancel()
		select {
		case err := <-done:
			if err != nil || len(events) != 0 {
				t.Errorf("shutdown returned %v with %d extra events", err, len(events))
			}
		case <-time.After(500 * time.Millisecond):
			t.Error("reader outlived cancellation")
		}
	})
	return wr, events
}

func nextInput(t *testing.T, events <-chan uv.Event) uv.Event {
	t.Helper()
	select {
	case e := <-events:
		return e
	case <-time.After(600 * time.Millisecond):
		t.Fatal("buffered key stranded on idle terminal")
		return nil
	}
}

func writeInput(t *testing.T, wr *os.File, s string) {
	t.Helper()
	if _, err := wr.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func TestAdjacentEscapePasteBudget(t *testing.T) {
	wr, events := terminalEvents(t)
	writeInput(t, wr, "\x1b")
	for range 4 {
		time.Sleep(225 * time.Millisecond)
		writeInput(t, wr, "\x1b")
		if k, ok := nextInput(t, events).(uv.KeyPressEvent); !ok || k.Code != uv.KeyEscape || k.Mod != 0 {
			t.Fatal("expected independent Escape")
		}
	}
	time.Sleep(200 * time.Millisecond)
	writeInput(t, wr, "[200~/def"+ansi.BracketedPasteEnd)
	if _, ok := nextInput(t, events).(uv.PasteStartEvent); !ok {
		t.Fatal("fresh prefix lost its paste budget")
	}
	if p, ok := nextInput(t, events).(uv.PasteEvent); !ok || p.Content != "2f646566" {
		t.Fatal("paste body reached key handling")
	}
	if _, ok := nextInput(t, events).(uv.PasteEndEvent); !ok {
		t.Fatal("missing end of paste")
	}
}

func TestBufferedEscapeWithCancelReader(t *testing.T) {
	wr, events := terminalEvents(t)
	writeInput(t, wr, "\x1b\x1b")
	for range 2 {
		if k, ok := nextInput(t, events).(uv.KeyPressEvent); !ok || k.Code != uv.KeyEscape || k.Mod != 0 {
			t.Fatal("expected independent Escape")
		}
	}
}

func TestMalformedAdjacentInput(t *testing.T) {
	for _, input := range []string{"\x1b[27", "\x1b[20", "\x9b200", "\x1b[" + strings.Repeat("0", 100)} {
		if got := readTerminal(t, input+bracket.Escape); got != bracket.Escape {
			t.Errorf("interrupted control of length %d reached UV", len(input))
		}
	}
	if got := readTerminal(t, "\xe2"); got != "\xe2" {
		t.Error("truncated UTF-8 was lost or held again")
	}
	const body = "\x1b\x1b" + bracket.Escape + "\x03"
	const open, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	if got := readTerminal(t, open+body+end); got != open+"1b1b1b5b32377503"+end {
		t.Error("literal control bytes in paste changed")
	}
}
