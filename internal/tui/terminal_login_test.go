package tui

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

func TestFirstAttachKeepsLoginInput(t *testing.T) {
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c}
	key := tea.KeyPressMsg{Code: 'a', Text: "a"}
	m.routeInput(key)
	var out terminalOutput
	out.clientModes(m, attachedMsg{id: 1})
	if len(c.typed) != 1 || c.typed[0] != key || c.typedBytes != 1 {
		t.Fatal("initial attachment dropped login input")
	}
}

func queueOldLoginInput(t *testing.T, m *model, overflow bool) {
	t.Helper()
	m.routeInput(tea.KeyPressMsg{Code: 'a', Text: "a"})
	m.routeInput(tea.PasteMsg{Content: "old"})
	if overflow {
		for range 255 {
			m.routeInput(tea.PasteMsg{Content: "x"})
		}
	}
	if m.conn.typedBytes == 0 || (m.conn.typedErr != "") != overflow {
		t.Fatal("unexpected initial login queue")
	}
	m.routeInput(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
}

func TestLoginTakeoverReplay(t *testing.T) {
	for _, tc := range []struct {
		name     string
		overflow bool
		want     string
	}{
		{"enter", false, "\r"},
		{"new input after overflow", true, "new\r"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				session := &app.Session{}
				c := &connecting{s: session}
				m := &model{conn: c, ov: c}
				var out terminalOutput
				out.clientModes(m, attachedMsg{id: 1})
				queueOldLoginInput(t, m, tc.overflow)
				out.clientModes(m, attachedMsg{id: 2})
				if c.typed != nil || c.typedBytes != 0 || c.typedErr != "" {
					t.Error("previous client's login input survived takeover")
				}
				if m.conn != c || m.ov != c || c.s != session || c.aborted {
					t.Fatal("takeover interrupted login")
				}
				checkStatus(t, m, "", false)
				if tc.overflow {
					m.routeInput(tea.PasteMsg{Content: "new"})
				}
				m.routeInput(tea.KeyPressMsg{Code: tea.KeyEnter})
				s := newScreen(8, 2)
				defer s.close()
				var in strings.Builder
				s.connect(&in)
				m.replayTypeAhead(c, s)
				synctest.Wait()
				if in.String() != tc.want {
					t.Fatal("login replay did not match the new client's input")
				}
			})
		})
	}
}

func TestLoginTakeoverReleasesPasteDestination(t *testing.T) {
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c}
	var out terminalOutput
	out.clientModes(m, attachedMsg{})
	m.routeInput(tea.PasteStartMsg{})
	m.routeInput(tea.PasteMsg{Content: "old"})
	m.ov = newPrompt("key", "value", true)
	m.setStatus("unrelated", true)
	out.clientModes(m, attachedMsg{})
	if m.bracket != nil || c.typed != nil {
		t.Fatal("untagged takeover retained a paste or its destination")
	}
	checkStatus(t, m, "unrelated", true)
}

func TestLoginCompletesAtTakeoverResize(t *testing.T) {
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c, ownerID: 1, w: 80, h: 24, filter: newInput()}
	queueOldLoginInput(t, m, false)
	var out terminalOutput
	var resized bool
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithWindowSize(80, 24),
		tea.WithFilter(func(model tea.Model, msg tea.Msg) tea.Msg {
			event := out.filterTerminal(model, msg)
			if _, ok := msg.(attachSizeMsg); ok {
				resized = true
				if m.ownerID != 2 || c.typed != nil || c.typedBytes != 0 || c.prefix || m.conn != c {
					t.Error("previous login input can replay during takeover resize")
				}
			}
			return event
		}))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	readControl(strings.NewReader("attached 2\n"), p)
	p.Quit()
	if err := <-done; err != nil || !resized || !out.replay {
		t.Fatalf("takeover incomplete: %v", err)
	}
}
