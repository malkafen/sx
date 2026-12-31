package tui

import (
	"encoding/hex"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestLegacyAltPaneKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 2)
		defer s.close()
		var input strings.Builder
		s.connect(&input)
		for _, tc := range []struct{ seq, want string }{
			{"[A", "[1;3A"}, {"OA", "[1;3A"}, {"[D", "[1;3D"},
			{"[3~", "[3;3~"}, {"[15~", "[15;3~"}, {"OP", "[1;3P"},
			{"[5~", "[5;3~"}, {"[1;5C", "[1;7C"}, {"[H", "[1;3H"},
		} {
			raw := "\x1b\x1b" + tc.seq
			for cut := range len(raw) {
				var r io.Reader
				if cut == 0 {
					r = strings.NewReader(readTerminal(t, raw))
				} else {
					r = unicodeReader(t, raw, cut, 5*time.Millisecond)
				}
				keys := legacyEvents(t, r)
				k, ok := (<-keys).(uv.KeyPressEvent)
				if !ok || k.Mod&uv.ModAlt == 0 || len(keys) != 0 {
					t.Fatalf("%s split at %d lost Alt or emitted extra events", tc.seq, cut)
				}
				s.key(tea.KeyPressMsg(k))
				synctest.Wait()
				if input.String() != "\x1b"+tc.want {
					t.Fatalf("%s split at %d sent incorrect pane input", tc.seq, cut)
				}
				input.Reset()
			}
		}
	})
}

func legacyEvents(t *testing.T, r io.Reader) <-chan uv.Event {
	t.Helper()
	events := make(chan uv.Event, 64)
	if err := uv.NewTerminalReader(r, "xterm").StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	return events
}

func TestLegacyAltAroundPaste(t *testing.T) {
	const key = "\x1b\x1b[A"
	const paste = ansi.BracketedPasteStart + key + ansi.BracketedPasteEnd
	raw := "\x1b" + paste + key
	for cut := range len(raw) + 1 {
		data := readDelayed(t, raw[:cut], time.Millisecond, raw[cut:])
		events := legacyEvents(t, strings.NewReader(data))
		if <-events != (uv.KeyPressEvent{Code: uv.KeyEscape}) || <-events != (uv.PasteStartEvent{}) ||
			<-events != (uv.PasteEvent{Content: hex.EncodeToString([]byte(key))}) || <-events != (uv.PasteEndEvent{}) ||
			<-events != (uv.KeyPressEvent{Code: uv.KeyUp, Mod: uv.ModAlt}) || len(events) != 0 {
			t.Fatalf("split at %d altered Escape, paste or following key", cut)
		}
	}
}

func TestAttachedLegacyAltKeys(t *testing.T) {
	var keys []tea.KeyPressMsg
	p := tea.NewProgram(&controlRecorder{}, tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
			if k, ok := msg.(tea.KeyPressMsg); ok {
				keys = append(keys, k)
			}
			return msg
		}))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	var in controlInput
	for _, seq := range []string{"[A", "OA", "[3~", "[15~"} {
		if !in.send(p, hex.EncodeToString([]byte("\x1b\x1b"+seq))) {
			t.Error("control input failed")
		}
	}
	in.finish()
	p.Quit()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := []rune{tea.KeyUp, tea.KeyUp, tea.KeyDelete, tea.KeyF5}
	if len(keys) != len(want) {
		t.Fatalf("received %d keys, want %d", len(keys), len(want))
	}
	for i, code := range want {
		if keys[i].Code != code || keys[i].Mod != tea.ModAlt {
			t.Errorf("lost key or Alt at index %d", i)
		}
	}
}
