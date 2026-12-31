package tui

import (
	"encoding/hex"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestLegacyAltCluster(t *testing.T) {
	for _, text := range []string{"e\u0301", "É\u0301", "✈\ufe0f", "👩\u200d💻", "🇩🇪", "\ue000\u0301"} {
		raw := "\x1b" + text
		t.Run("standalone/"+text, func(t *testing.T) {
			var keys []tea.Msg
			for event := range legacyEvents(t, strings.NewReader(readTerminal(t, raw))) {
				keys = append(keys, tea.KeyPressMsg(event.(uv.KeyPressEvent)))
			}
			checkAltCluster(t, keys, raw)
		})
		t.Run("attached/"+text, func(t *testing.T) {
			m := loginInput(t, inputRecord(raw))
			checkAltCluster(t, m.conn.typed, raw)
		})
	}
}

func checkAltCluster(t *testing.T, keys []tea.Msg, want string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 2)
		defer s.close()
		var input strings.Builder
		s.connect(&input)
		for i, msg := range keys {
			key, ok := msg.(tea.KeyPressMsg)
			if !ok || (key.Mod&tea.ModAlt != 0) != (i == 0) {
				t.Fatalf("wrong event or Alt modifier on key %d", i)
			}
			s.key(key)
		}
		synctest.Wait()
		if input.String() != want {
			t.Errorf("pane input changed, got %d bytes, want %d", input.Len(), len(want))
		}
	})
}

func TestAltClusterAroundPaste(t *testing.T) {
	const key = "\x1b✈\ufe0f"
	const raw = key + ansi.BracketedPasteStart + key + ansi.BracketedPasteEnd + key
	base := uv.KeyPressEvent{Code: '✈', Mod: uv.ModAlt}
	mark := uv.KeyPressEvent{Code: '\ufe0f', Text: "\ufe0f"}
	body := uv.PasteEvent{Content: hex.EncodeToString([]byte(key))}
	synctest.Test(t, func(t *testing.T) {
		for cut := range len(raw) + 1 {
			var r pasteReader
			wire := r.split(nil, []byte(raw[:cut]))
			rest := r.pending.Resume([]byte(raw[cut:]))
			wire = r.split(wire, rest)
			events := legacyEvents(t, strings.NewReader(string(wire)))
			for _, want := range []uv.Event{base, mark, uv.PasteStartEvent{}, body, uv.PasteEndEvent{}, base, mark} {
				if <-events != want {
					t.Fatalf("split at %d changed key or paste", cut)
				}
			}
			if len(events) != 0 {
				t.Fatalf("split at %d emitted extra events", cut)
			}
		}
	})
}

func TestAltClusterUnrelatedInput(t *testing.T) {
	const raw = "aAÉ\u0301👩\u200d💻\x1ba\x1bA\x1b[97;33u\x1b[97;4u\x1b[1;3A\x1bOP"
	if readTerminal(t, raw) != raw {
		t.Fatal("ordinary text or keyboard report changed")
	}
}
