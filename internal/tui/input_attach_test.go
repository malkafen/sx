package tui

import (
	"bytes"
	"encoding/hex"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/server"
)

func TestOrderedClientInput(t *testing.T) {
	setup(t, "lab")
	for _, tc := range []struct {
		name, old, next string
		detach          bool
	}{
		{"takeover", "\x02", "d", false},
		{"pending escape", "\x02\x1b[33", "d", false},
		{"new prefix", "\x02", "\x02d", true},
		{"old paste", "\x02" + ansi.BracketedPasteStart + ansi.BracketedPasteEnd, "d", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var control bytes.Buffer
			m := New(Options{Tenant: "lab", Control: &control, Prefix: "ctrl+b"}).(*model)
			defer m.shutdown()
			var out terminalOutput
			p := tea.NewProgram(m, tea.WithWindowSize(80, 24), tea.WithInput(nil), tea.WithOutput(io.Discard),
				tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithFilter(out.clientModes))
			done := make(chan error, 1)
			go func() {
				_, err := p.Run()
				done <- err
			}()
			input := func(data string) string {
				return server.CtlAttached + "\n" + server.CtlInput + hex.EncodeToString([]byte(data)) + "\n"
			}
			readControl(strings.NewReader(input(tc.old)+input(tc.next)), p)
			p.Send(tea.Quit())
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !tc.detach && m.pending != "d" {
				t.Fatal("first key did not reach the list")
			}
			if (control.String() == server.CtlDetach+"\n") != tc.detach {
				t.Fatalf("unexpected detach, wrote %d bytes", control.Len())
			}
		})
	}
}
