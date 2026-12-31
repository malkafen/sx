package tui

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/server"
)

type controlRecorder struct{ msgs []tea.Msg }

func (*controlRecorder) Init() tea.Cmd  { return nil }
func (*controlRecorder) View() tea.View { return tea.View{} }

func (r *controlRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case awayMsg, openMsg, attachedMsg:
		r.msgs = append(r.msgs, msg)
	}
	return r, nil
}

func TestReadControl(t *testing.T) {
	long := strings.Repeat("x", 64*1024)
	lines := []string{
		server.CtlAttached, server.CtlAttached,
		server.CtlAway, server.CtlAway,
		"attached ", "attached 0", "attached +1", "attached -1", "attached 01",
		"attached 1 extra", "attached  1", "attached 18446744073709551616",
		"unknown", server.CtlOpen + "{",
		server.CtlOpen + `{"Tenant":"lab","Target":"web","Args":["-p","2222"],"Groups":["app"]}`,
		server.CtlAttached, server.CtlAttached,
		server.CtlOpen + `{"Filter":"` + long + `"}`,
		server.CtlOpen + `{"Target":"db"}`,
	}
	want := []tea.Msg{
		attachedMsg{}, attachedMsg{},
		awayMsg(true),
		openMsg{Options{Tenant: "lab", Target: "web", Args: []string{"-p", "2222"}, Groups: []string{"app"}}},
		awayMsg(false), attachedMsg{}, attachedMsg{},
		openMsg{Options{Filter: long}},
		openMsg{Options{Target: "db"}},
	}

	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	r := &controlRecorder{}
	p := tea.NewProgram(r, tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard),
		tea.WithContext(ctx), tea.WithoutSignalHandler(), tea.WithoutRenderer())
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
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

func TestDetachFollowsInputOwner(t *testing.T) {
	setup(t, "lab")
	var control bytes.Buffer
	m := New(Options{Tenant: "lab", Control: &control, Prefix: "ctrl+b"}).(*model)
	defer m.shutdown()
	var out terminalOutput
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithWindowSize(80, 24), tea.WithoutSignalHandler(), tea.WithoutRenderer(), tea.WithFilter(out.clientModes))
	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()
	const prefixD = "input 0264\n"
	lines := "attached 9\n" + prefixD + "attached 10\n" + prefixD + "attached\n" + prefixD
	readControl(strings.NewReader(lines), p)
	p.Quit()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if control.String() != "detach 9\ndetach 10\ndetach\n" {
		t.Error("detach did not follow the attachment that sent prefix d")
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
