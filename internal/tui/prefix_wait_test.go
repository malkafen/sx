package tui

import (
	"encoding/hex"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestTerminalLatePaste(t *testing.T) {
	const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	const body = "/abc\r\x1b[O界"
	paste := start + hex.EncodeToString([]byte(body)) + end + "next"
	for _, tc := range []struct {
		name, prefix string
		delay        time.Duration
		rest, want   string
	}{
		{"escape", "\x1b", 200, "[200~" + body + end + "next", paste},
		{"alt-bracket", "\x1b[", 200, "200~" + body + end + "next", paste},
		{"typing", "\x1b", 23, "/def", "\x1b[27u/def"},
		{"mismatch", "\x1b", 23, "[20x[200~", "\x1b[27u[20x[200~"},
		{"unicode", "\x1b", 23, "Л200~", "\x1b[27uЛ200~"},
		{"alt", "\x1b", 5, "/", "\x1b/"},
		{"closing", start + body + "\x1b", 200, "[201~next", paste},
		{"adjacent", start + end + "\x1b", 200, "[200~" + body + end + "next", start + end + paste},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readDelayed(t, tc.prefix, tc.delay*time.Millisecond, tc.rest)
			if got != tc.want {
				t.Errorf("delayed input changed: got %d bytes, want %d", len(got), len(tc.want))
			}
		})
	}
}

func readDelayed(t *testing.T, prefix string, delay time.Duration, rest string) string {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	if _, err := wr.WriteString(prefix); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(delay)
		_, err := wr.WriteString(rest)
		wr.Close()
		done <- err
	}()
	data, err := io.ReadAll(&pasteReader{File: rd})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGrowingPastePrefix(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	if _, err := wr.WriteString("[2"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		time.Sleep(65 * time.Millisecond)
		_, err := wr.WriteString("00~/abc" + ansi.BracketedPasteEnd)
		done <- err
	}()
	r := pasteReader{File: rd}
	var p [128]byte
	p[0] = ansi.ESC
	data, err := r.complete(p[:], 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if string(data) != ansi.BracketedPasteStart {
		t.Fatal("partial paste released as keys")
	}
}

func TestGrowingLatePastePrefix(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	if _, err := wr.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer wr.Close()
		time.Sleep(200 * time.Millisecond)
		if _, err := wr.WriteString("[02"); err != nil {
			done <- err
			return
		}
		time.Sleep(65 * time.Millisecond)
		_, err := wr.WriteString("00;1~/abc" + ansi.BracketedPasteEnd)
		done <- err
	}()
	data, err := io.ReadAll(&pasteReader{File: rd})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err != nil || string(data) != ansi.BracketedPasteStart+"2f616263"+ansi.BracketedPasteEnd {
		t.Fatalf("expected a canonical paste with encoded body, err %v", err)
	}
}

func TestTerminalStandaloneEscape(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	var buf [4096]byte
	if _, err := wr.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if n, err := r.Read(buf[:]); err != nil || string(buf[:n]) != "\x1b[27u" {
		t.Fatalf("expected separate escape, err %v", err)
	}
	if elapsed := time.Since(before); elapsed < 200*time.Millisecond || elapsed > 500*time.Millisecond {
		t.Errorf("standalone escape took %v", elapsed)
	}
	const rest = "[200~abc"
	if _, err := wr.WriteString(rest); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Read(buf[:]); err != nil || string(buf[:n]) != rest {
		t.Fatalf("already delivered escape reused, err %v", err)
	}
}

func TestAdjacentPasteReads(t *testing.T) {
	const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	for size := 1935; size <= 2050; size++ {
		body := strings.Repeat("x", size)
		input := start + body + end + start + "/abc" + end
		want := start + hex.EncodeToString([]byte(body)) + end + start + "2f616263" + end
		if got := readTerminal(t, input); got != want {
			t.Errorf("first paste length %d: got %q", size, got[max(0, len(got)-28):])
		}
	}
}

func readTerminal(t *testing.T, input string) string {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	if _, err := wr.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
	r := pasteReader{File: rd}
	var p [4096]byte
	var got strings.Builder
	for {
		n, err := r.Read(p[:])
		got.Write(p[:n])
		if err == io.EOF {
			return got.String()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNumericPasteRead(t *testing.T) {
	for _, start := range []string{"\x1b[0200~", "\x1b[200;1~", "\x9b00200~"} {
		want := start + "2f616263" + ansi.BracketedPasteEnd
		if got := readTerminal(t, start+"/abc"+ansi.BracketedPasteEnd); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestQuitDuringPartialMarker(t *testing.T) {
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	r := pasteReader{File: rd}
	if _, err := wr.WriteString("\x1b[20"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	go func() {
		var buf [4096]byte
		n, err := r.Read(buf[:])
		done <- result{n, err}
	}()
	waitForMarkerRead(t, &r)
	if _, err := r.Read(nil); err != io.ErrClosedPipe {
		t.Errorf("overlapping read: %v", err)
	}
	r.quitting.Store(true)
	select {
	case got := <-done:
		if got.n != 0 || got.err != nil {
			t.Fatalf("shutdown read: got (%d, %v), want (0, nil)", got.n, got.err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("read outlived terminal shutdown")
	}
}

func waitForMarkerRead(t *testing.T, r *pasteReader) {
	t.Helper()
	// Taking the reader lock here can make Read reject the first call as overlapping.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		ready, err := r.poll(1)
		if err != nil {
			t.Fatal(err)
		}
		if !ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("reader did not consume the partial marker")
}
