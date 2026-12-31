package tui

import (
	"context"
	"encoding/hex"
	"io"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/server"
)

func loginInput(t *testing.T, records string) *model {
	t.Helper()
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c, w: 80, h: 24, filter: newInput()}
	var out terminalOutput
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithWindowSize(80, 24), tea.WithoutSignalHandler(), tea.WithoutRenderer(),
		tea.WithFilter(func(state tea.Model, msg tea.Msg) tea.Msg {
			if _, ok := msg.(pasteOverflowMsg); ok && (c.typedBytes != 1 || len(c.typed) != 1 || m.bracket == nil) {
				t.Error("overflow arrived out of order")
			}
			return out.clientModes(state, msg)
		}))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	readControl(strings.NewReader(records), p)
	p.Send(tea.Quit())
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return m
}

func inputRecord(s string) string {
	return server.CtlInput + hex.EncodeToString([]byte(s)) + "\n"
}

func TestLoginPasteOverflowRecord(t *testing.T) {
	m := loginInput(t, inputRecord("a"+ansi.BracketedPasteStart)+server.CtlPasteOverflow+"\n"+inputRecord("\r"))
	c := m.conn
	checkStatus(t, m, "paste over 16 MiB skipped", true)
	if m.bracket != nil || c.typedErr == "" || len(c.typed) != 2 || c.typed[1].(tea.KeyPressMsg).Code != tea.KeyEnter {
		t.Fatal("overflow did not invalidate the login batch through Enter")
	}
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		m.replayTypeAhead(c, s)
		synctest.Wait()
		checkStatus(t, m, "pane input full, queued input skipped", true)
		if len(s.q) != 0 || c.typed != nil || c.typedErr != "" || c.typedBytes != 0 {
			t.Fatal("incomplete command sent or retained")
		}
	})
}

func TestLoginPasteLiteralOverflowRecord(t *testing.T) {
	const body = "\n" + server.CtlPasteOverflow + "\n"
	open, end := ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	m := loginInput(t, inputRecord(open)+inputRecord(end)+inputRecord(open)+inputRecord(body+end)+inputRecord("\r"))
	c := m.conn
	if c.typedErr != "" || len(c.typed) != 2 || c.typed[0].(tea.PasteMsg).Content != body || m.status != "" {
		t.Fatal("empty paste or literal text treated as overflow")
	}
}
