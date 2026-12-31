package server

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/malkafen/sx/internal/bracket"

	"github.com/charmbracelet/x/ansi"
)

func TestClientPasteBoundaries(t *testing.T) {
	const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	paste := "a\x1b[20x" + start + strings.Repeat("界\n", 2048) + end + start + "two" + end + "tail"
	for _, size := range []int{1, 2, 5, 6, 7, 4096, len(paste)} {
		var in clientInput
		in.Lock()
		defer in.Unlock()
		var out bytes.Buffer
		for p := []byte(paste); len(p) > 0; {
			n := min(size, len(p))
			if err := in.write(&out, p[:n]); err != nil {
				t.Fatal(err)
			}
			p = p[n:]
		}
		if out.String() != paste || in.body != nil {
			t.Errorf("chunk %d: got %d bytes", size, out.Len())
		}
	}
}

func TestClientPasteTakeover(t *testing.T) {
	const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	for split := 1; split <= len(start); split++ {
		var in clientInput
		in.Lock()
		defer in.Unlock()
		var out bytes.Buffer
		for _, part := range []string{start[:split], start[split:] + "old" + end[:4]} {
			if err := in.write(&out, []byte(part)); err != nil {
				t.Fatal(err)
			}
		}
		if out.String() != start {
			t.Fatalf("before attach: %q", out.String())
		}
		if err := in.reset(&out); err != nil {
			t.Fatal(err)
		}
		next := "typed" + start + "new" + end
		if err := in.write(&out, []byte(next)); err != nil {
			t.Fatal(err)
		}
		if out.String() != start+end+next {
			t.Fatalf("after attach: %q", out.String())
		}
	}
}

func TestEightBitPasteTakeover(t *testing.T) {
	const begin = "\x9b200~"
	const end = "\x9b201~"
	for _, finish := range []string{end, ansi.BracketedPasteEnd} {
		var in clientInput
		in.Lock()
		defer in.Unlock()
		var out bytes.Buffer
		complete := "Л200~" + begin + "Л201~text" + finish
		for _, b := range []byte(complete + begin + "discard") {
			if err := in.write(&out, []byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := in.reset(&out); err != nil {
			t.Fatal(err)
		}
		if err := in.write(&out, []byte("new")); err != nil {
			t.Fatal(err)
		}
		if got, want := out.String(), complete+begin+ansi.BracketedPasteEnd+"new"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestClientPartialPasteStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, mark := range []string{ansi.BracketedPasteStart, "\x9b200~", "Л"} {
			for pos := 1; pos < len(mark); pos++ {
				var in clientInput
				var out bytes.Buffer
				if err := in.write(&out, []byte(mark[:pos])); err != nil {
					t.Fatal(err)
				}
				if err := in.reset(&out); err != nil {
					t.Fatal(err)
				}
				next := mark[pos:] + "normal"
				if err := in.write(&out, []byte(next)); err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * bracket.JoinWait)
				synctest.Wait()
				if out.String() != next {
					t.Errorf("interrupted %q at %d: got %q, want %q", mark, pos, out.String(), next)
				}
			}
		}
	})
}

func TestClientEscapeTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var in clientInput
		var out bytes.Buffer
		in.Lock()
		err := in.write(&out, []byte{ansi.ESC})
		in.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(bracket.JoinWait)
		synctest.Wait()
		if out.String() != "\x1b[27u" {
			t.Errorf("lone escape: %q", out.String())
		}
	})
}

func writeClientInput(t *testing.T, in *clientInput, out *bytes.Buffer, data string) {
	t.Helper()
	in.Lock()
	defer in.Unlock()
	if err := in.write(out, []byte(data)); err != nil {
		t.Fatal(err)
	}
}

func TestClientLatePaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
		for split := 1; split < len(start); split++ {
			var in clientInput
			var out bytes.Buffer
			writeClientInput(t, &in, &out, start[:split])
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			if out.Len() != 0 {
				t.Fatalf("split %d: key delivered before paste", split)
			}
			for _, b := range start[split:] {
				writeClientInput(t, &in, &out, string(b))
				time.Sleep(30 * time.Millisecond)
			}
			writeClientInput(t, &in, &out, "/abc\r")
			if out.String() != start {
				t.Errorf("split %d: unclosed paste escaped", split)
			}
			writeClientInput(t, &in, &out, end+"next")
			if out.String() != start+"/abc\r"+end+"next" {
				t.Errorf("split %d: paste or following input changed", split)
			}
		}
	})
}

func TestClientLateTyping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, text := range []string{"/def", "[20x", "[20", "[200~"} {
			var in clientInput
			var out bytes.Buffer
			writeClientInput(t, &in, &out, "\x1b")
			time.Sleep(23 * time.Millisecond)
			synctest.Wait()
			if text == "[200~" {
				time.Sleep(bracket.JoinWait)
			}
			writeClientInput(t, &in, &out, text)
			if text == "[20" {
				time.Sleep(bracket.JoinWait)
				synctest.Wait()
			}
			if out.String() != "\x1b[27u"+text {
				t.Errorf("ordinary typing of length %d changed or delayed", len(text))
			}
		}
	})
}

func TestClientLatePasteTakeover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
		for _, pos := range []int{1, 2, 4, len(start)} {
			var in clientInput
			var out bytes.Buffer
			writeClientInput(t, &in, &out, start[:1])
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			old := start[1:pos]
			want := ""
			if pos == len(start) {
				old += "discard"
				want = start + end
			}
			if old != "" {
				writeClientInput(t, &in, &out, old)
			}
			in.Lock()
			err := in.reset(&out)
			in.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			next := start[pos:] + "/def"
			writeClientInput(t, &in, &out, next)
			time.Sleep(2 * bracket.JoinWait)
			synctest.Wait()
			if out.String() != want+next {
				t.Errorf("takeover at %d joined client input", pos)
			}
		}
	})
}

func TestClientLargePaste(t *testing.T) {
	var in clientInput
	var out bytes.Buffer
	for _, part := range []string{ansi.BracketedPasteStart, strings.Repeat("a", pasteLimit), "discard", ansi.BracketedPasteEnd, "next"} {
		if err := in.write(&out, []byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if got := out.String(); got != ansi.BracketedPasteStart+ansi.BracketedPasteEnd+"next" {
		t.Errorf("oversized paste produced %d bytes", len(got))
	}
}

func TestExpiredClientPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, part := range []string{"\x1b[", "\x1b[2", "\x1b[20", "\x1b[200", "\x9b2", "\x9b20"} {
			var in clientInput
			var out bytes.Buffer
			in.Lock()
			err := in.write(&out, []byte(part))
			in.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * bracket.JoinWait)
			synctest.Wait()
			if err := in.write(&out, []byte("0~/abc")); err != nil {
				t.Fatal(err)
			}
			want := "0~/abc"
			if part == "\x1b[" {
				want = "\x1b[91;3u" + want
			}
			if out.String() != want {
				t.Errorf("after %q: got %q, want %q", part, out.String(), want)
			}
		}
	})
}

func TestNumericPasteTakeover(t *testing.T) {
	for _, start := range []string{"\x1b[0200~", "\x1b[200;1~", "\x9b00200~"} {
		var in clientInput
		var out bytes.Buffer
		in.Lock()
		for _, b := range []byte(start + "unfinished") {
			if err := in.write(&out, []byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := in.reset(&out); err != nil {
			t.Fatal(err)
		}
		if err := in.write(&out, []byte("next")); err != nil {
			t.Fatal(err)
		}
		in.Unlock()
		if got := out.String(); got != start+ansi.BracketedPasteEnd+"next" {
			t.Fatalf("after %q: got %q", start, got)
		}
	}
}

func TestClientTimedKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			prefix     string
			gap        time.Duration
			rest, want string
		}{
			{"\x1b", 19, "/", "\x1b/"},
			{"\x1b", 20, "/", "\x1b[27u/"},
			{"\x1b[", 23, "x", "\x1b[91;3ux"},
			{"\x1b", 23, "Л200~", "\x1b[27uЛ200~"},
			{"\x1b", 251, "[200~", "\x1b[27u[200~"},
			{"\x1b[", 251, "200~", "\x1b[91;3u200~"},
		} {
			var in clientInput
			var out bytes.Buffer
			writeClientInput(t, &in, &out, tc.prefix)
			time.Sleep(tc.gap * time.Millisecond)
			synctest.Wait()
			writeClientInput(t, &in, &out, tc.rest)
			if out.String() != tc.want {
				t.Errorf("incorrect key after %d ms gap", tc.gap)
			}
			time.Sleep(bracket.JoinWait)
			synctest.Wait()
			if out.String() != tc.want {
				t.Error("delivered key was replayed")
			}
		}
	})
}

func TestClientGrowingPrefixDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var in clientInput
		var out bytes.Buffer
		writeClientInput(t, &in, &out, "a\x1b")
		for _, part := range []string{"[", "0", "0", "0"} {
			time.Sleep(200 * time.Millisecond)
			writeClientInput(t, &in, &out, part)
			in.Lock()
			got := out.String()
			in.Unlock()
			if got != "a" {
				t.Fatal("ordinary text delayed or partial marker released early")
			}
		}
		time.Sleep(200 * time.Millisecond)
		synctest.Wait()
		if out.String() != "a\x1b[27u[000" {
			t.Fatal("growing marker extended the total deadline")
		}
	})
}

func TestX10CoordinatesDoNotStartPaste(t *testing.T) {
	for _, head := range []string{"\x1b[M", "\x9bM"} {
		input := head + " !\x9b200~x"
		for i := 1; i < len(input); i++ {
			var c clientInput
			var dst bytes.Buffer
			if err := c.write(&dst, []byte(input[:i])); err != nil {
				t.Fatal(err)
			}
			if err := c.write(&dst, []byte(input[i:])); err != nil {
				t.Fatal(err)
			}
			if c.clear() || dst.String() != input {
				t.Fatalf("mouse report changed at %d", i)
			}
		}
	}
}
