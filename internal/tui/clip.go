package tui

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const clipWait = 2 * time.Second

// Clipboard requests of the panes and sx's own copies are numbered when
// they are made: copies run as concurrent commands and a hidden tab's
// request is taken late, so an older one must not replace a newer copy.
var (
	clipSeq  atomic.Uint64
	clipMu   sync.Mutex
	clipDone uint64 // number of the latest copy, guarded by clipMu
)

func copyNewer(at uint64, s string) (ok bool, err error) {
	clipMu.Lock()
	defer clipMu.Unlock()
	if at <= clipDone {
		return false, nil
	}
	clipDone = at
	return true, copyText(s)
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
		_, err = os.Stdout.WriteString("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(s)) + "\a")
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
