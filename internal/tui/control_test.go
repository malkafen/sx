package tui

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/server"
)

type controlRecorder struct{ msgs []tea.Msg }

func (*controlRecorder) Init() tea.Cmd { return nil }
func (*controlRecorder) View() string  { return "" }

func (r *controlRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case awayMsg, openMsg:
		r.msgs = append(r.msgs, msg)
	}
	return r, nil
}

func TestReadControl(t *testing.T) {
	long := strings.Repeat("x", 64*1024)
	lines := []string{
		server.CtlAttached, server.CtlAttached,
		server.CtlAway, server.CtlAway,
		"unknown", server.CtlOpen + "{",
		server.CtlOpen + `{"Tenant":"lab","Target":"web","Args":["-p","2222"],"Groups":["app"]}`,
		server.CtlAttached, server.CtlAttached,
		server.CtlOpen + `{"Filter":"` + long + `"}`,
		server.CtlOpen + `{"Target":"db"}`,
	}
	want := []tea.Msg{
		awayMsg(true),
		openMsg{Options{Tenant: "lab", Target: "web", Args: []string{"-p", "2222"}, Groups: []string{"app"}}},
		awayMsg(false),
		openMsg{Options{Filter: long}},
		openMsg{Options{Target: "db"}},
	}

	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	r := &controlRecorder{}
	// RestoreTerminal starts a new reader even when the original input was nil.
	p := tea.NewProgram(r, tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard),
		tea.WithContext(ctx), tea.WithoutSignalHandler(), tea.WithoutRenderer())
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	p.Send(struct{}{}) // ReleaseTerminal needs the event loop to be running.
	readControl(strings.NewReader(strings.Join(lines, "\n")), p)
	p.Quit()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(r.msgs) != len(want) {
		t.Fatalf("got %d control messages, want %d", len(r.msgs), len(want))
	}
	for i, msg := range want {
		if !reflect.DeepEqual(r.msgs[i], msg) {
			t.Errorf("message %d: %#.200v, want %#.200v", i, r.msgs[i], msg)
		}
	}
}

func TestDetachControl(t *testing.T) {
	var out bytes.Buffer
	reader, writer := io.Pipe()
	reader.Close()
	defer writer.Close()
	for _, tc := range []struct {
		name    string
		control io.ReadWriter
		status  string
	}{
		{"disabled", nil, "no detach: detach: false in config.yaml"},
		{"connected", &out, "ready"},
		{"disconnected", struct {
			io.Reader
			io.Writer
		}{reader, writer}, "detach: io: read/write on closed pipe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &model{control: tc.control}
			m.setStatus("ready", false)
			if cmd := m.detach(); cmd != nil || m.status != tc.status || m.isErr != (tc.control != &out) {
				t.Fatalf("detach: command %v, status %q, error %v", cmd != nil, m.status, m.isErr)
			}
		})
	}
	if got := out.String(); got != server.CtlDetach+"\n" {
		t.Fatalf("detach wrote %q", got)
	}
}
