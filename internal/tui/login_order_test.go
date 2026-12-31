package tui

import (
	"context"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

func TestLoginReplayOrdering(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before bool
		want   string
	}{
		{"login first", true, "first"},
		{"takeover first", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replayAtTakeover(t, tc.before); got != tc.want {
				t.Fatalf("pane received %q, want %q", got, tc.want)
			}
		})
	}
}

func replayAtTakeover(t *testing.T, before bool) string {
	t.Helper()
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	defer m.shutdown()
	c := &connecting{s: &app.Session{}}
	m.conn, m.ov, m.ownerID = c, c, 1
	var out terminalOutput
	s := newScreen(80, 24)
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithWindowSize(80, 24),
		tea.WithFilter(func(model tea.Model, msg tea.Msg) tea.Msg {
			if _, ok := msg.(attachSizeMsg); !ok {
				return out.filterTerminal(model, msg)
			}
			if c.typedBytes != len("first") {
				t.Error("takeover overtook input from the previous decoder")
			}
			login := func() { m.endConn(c); m.replayTypeAhead(c, s) }
			if before {
				login()
			}
			event := out.filterTerminal(model, msg)
			if !before {
				login()
			}
			return event
		}))
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	readControl(strings.NewReader(inputRecord("first")+"attached 2\n"), p)
	p.Quit()
	err := <-done
	s.close()
	if err != nil || m.ownerID != 2 || m.conn != nil {
		t.Fatalf("incomplete takeover or login: %v", err)
	}
	var input strings.Builder
	for data := range s.q {
		input.Write(data)
	}
	return input.String()
}
