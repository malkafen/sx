package tui

import (
	"context"
	"encoding/hex"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A decoder can still have keys queued when the next attach arrives. EOF
// flushes them before the reset and isolates incomplete escape sequences.
type controlInput struct {
	writer *io.PipeWriter
	done   chan struct{}
	paste  pasteReader
}

func (in *controlInput) send(p *tea.Program, data string) bool {
	raw, err := hex.DecodeString(data)
	if err != nil {
		return false
	}
	if in.writer == nil {
		r, w := io.Pipe()
		in.writer, in.done = w, make(chan struct{})
		go in.decode(p, r)
	}
	_, err = in.writer.Write(in.paste.encode(nil, raw))
	return err == nil
}

func (in *controlInput) decode(p *tea.Program, r *io.PipeReader) {
	defer close(in.done)
	defer r.Close()
	events := make(chan uv.Event)
	reader := uv.NewTerminalReader(r, os.Getenv("TERM"))
	go func() {
		defer close(events)
		if err := reader.StreamEvents(context.Background(), events); err != nil {
			p.Send(tea.Quit())
		}
	}()
	for event := range events {
		p.Send(event)
	}
}

func (in *controlInput) finish() {
	if in.writer != nil {
		in.writer.Close()
		<-in.done
		*in = controlInput{}
	}
}
