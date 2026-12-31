package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
)

func TestRejectedLivePaste(t *testing.T) {
	for _, reason := range []string{"overflow", "peer gone", "prompt", "focus changed"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, p, q := mousePanes(t)
				var input strings.Builder
				p.scr.connect(&input)
				if reason == "peer gone" {
					p.sync, q.sync = true, true
				}
				m.Update(decodeKey(t, "a"))
				m.Update(tea.PasteStartMsg{})
				rejectLivePaste(m, p, q, reason)
				m.Update(decodeKey(t, "\r"))
				synctest.Wait()
				if input.String() != "a" || !m.isErr || !strings.Contains(m.status, "Ctrl+C") {
					t.Error("lost paste left Enter enabled or failed to warn")
				}
				m.Update(decodeKey(t, "\x03"))
				m.Update(decodeKey(t, "c"))
				m.Update(decodeKey(t, "\r"))
				synctest.Wait()
				if input.String() != "a\x03c\r" {
					t.Error("pane did not resume after Ctrl+C")
				}
			})
		})
	}
}

func rejectLivePaste(m *model, p, q *pane, reason string) {
	switch reason {
	case "overflow":
		m.Update(pasteOverflowMsg{})
	case "peer gone":
		q.done = true
	case "prompt":
		m.ov = newPrompt("key", "value", true)
	case "focus changed":
		m.tab().focus = q
	}
	if reason != "overflow" {
		m.Update(tea.PasteMsg{Content: "b"})
		m.Update(tea.PasteEndMsg{})
	}
	m.ov = nil
	m.tab().focus = p
}

func TestNarrowLivePaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		var input strings.Builder
		p.scr.connect(&input)
		m.Update(tea.PasteStartMsg{})
		m.sized, m.w = true, 1
		m.Update(tea.PasteMsg{Content: "b"})
		m.Update(tea.PasteEndMsg{})
		m.Update(decodeKey(t, "\r"))
		synctest.Wait()
		if input.String() != "b\r" || m.isErr {
			t.Fatal("width alone should not reject a paste in a live pane")
		}
	})
}
