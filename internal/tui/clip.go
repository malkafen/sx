package tui

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/ttyio"
)

const clipWait = 2 * time.Second

// Bubbles returns an unaddressed paste message. Keep it out of the normal
// dispatch path, where it would reach whichever field has focus on delivery.
type inputPaste struct {
	field  *textinput.Model
	owner  overlay
	tenant string
}

func (m *model) cancelStalePaste() {
	p := m.pasting
	if p != nil && (m.away || m.ov != p.owner || m.tenant != p.tenant ||
		p.owner == nil && (!m.typing || m.active != 0)) {
		m.pasting = nil
	}
}

func (m *model) pasteInto(field *textinput.Model) tea.Cmd {
	if m.pasting != nil {
		return nil
	}
	p := &inputPaste{field: field, owner: m.ov, tenant: m.tenant}
	m.pasting = p
	return func() tea.Msg {
		reply := textinput.Paste()
		return applyMsg(func(m *model) tea.Cmd {
			if m.pasting != p {
				return nil
			}
			m.pasting = nil
			if _, failed := reply.(error); failed {
				m.setStatus("clipboard read failed", true)
				return nil
			}
			if p.field == &m.filter {
				return m.updateFilter(reply)
			}
			// A blurred textinput ignores updates, even a paste requested before Tab.
			if !p.field.Focused() {
				p.field.Focus()
				defer p.field.Blur()
			}
			var cmd tea.Cmd
			*p.field, cmd = p.field.Update(reply)
			return cmd
		})
	}
}

// Clipboard requests of the panes and sx's own copies are numbered when
// they are made: copies run as concurrent commands and a hidden tab's
// request is taken late, so an older one must not replace a newer copy.
var (
	clipSeq  atomic.Uint64
	clipMu   sync.Mutex
	clipDone atomic.Uint64 // Update must not wait for a clipboard command holding clipMu.
)

func copyNewer(at uint64, s string) (ok bool, err error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if at <= clipDone.Load() {
		return false, nil
	}
	err = copyText(s)
	clipDone.Store(at)
	return true, err
}

// copyText puts s into tmux's buffer inside tmux (tmux 3.2+ passes it on to
// the outer terminal with -w), else to the terminal with OSC 52; also, best
// effort, with the system's clipboard tool. It fails only when every way
// failed.
var copyText = func(s string) error {
	var err error
	if os.Getenv("TMUX") != "" {
		if err = pipeTo(s, "tmux", "load-buffer", "-w", "-"); err != nil {
			err = pipeTo(s, "tmux", "load-buffer", "-")
		}
	} else {
		wire := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(s)) + "\a"
		if ttyio.Background(int(os.Stdout.Fd())) {
			err = io.ErrClosedPipe
		} else {
			_, err = os.Stdout.WriteString(wire)
		}
	}
	if tool := clipTool(); tool != nil && pipeTo(s, tool[0], tool[1:]...) == nil {
		return nil
	}
	return err
}

// clipTool is the command that sets the system clipboard, nil if none.
func clipTool() []string {
	have := func(name string) bool { _, err := exec.LookPath(name); return err == nil }
	switch runtime.GOOS {
	case "darwin":
		return []string{"pbcopy"}
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" && have("wl-copy") {
			return []string{"wl-copy"}
		}
		if os.Getenv("DISPLAY") != "" {
			if have("xclip") {
				return []string{"xclip", "-selection", "clipboard"}
			}
			if have("xsel") {
				return []string{"xsel", "--clipboard", "--input"}
			}
		}
	}
	return nil
}

func pipeTo(s, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), clipWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(s)
	return cmd.Run()
}
