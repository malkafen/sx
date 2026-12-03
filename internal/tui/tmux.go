package tui

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/config"
)

const tmuxWait = time.Second

// tmuxMsg carries tmuxVia's answer.
type tmuxMsg struct{ via string }

// tmuxCheck looks up tmuxVia in the background.
func tmuxCheck(pfx config.Prefix) tea.Cmd {
	if os.Getenv("TMUX") == "" {
		return nil
	}
	return func() tea.Msg { return tmuxMsg{tmuxVia(pfx)} }
}

// tmuxVia is the key to type after tmux's prefix to pass sx's prefix on when
// sx runs inside tmux with the same prefix (prefix or prefix2): "b" when it
// is bound to send-prefix (sx binds a free b itself), the prefix's own key
// name when only that is bound, "" when tmux takes another prefix, sx is not
// in tmux or there is no such key.
func tmuxVia(pfx config.Prefix) string {
	if os.Getenv("TMUX") == "" {
		return ""
	}
	for _, opt := range []string{"prefix", "prefix2"} {
		name, err := tmux("show", "-gv", opt)
		if err != nil {
			return ""
		}
		if p, err := config.ParsePrefix(name); err != nil || p.Byte != pfx.Byte {
			continue
		}
		send := "send-prefix"
		if opt == "prefix2" {
			send += " -2"
		}
		sends := func(key string) (bound, ok bool) {
			out, err := tmux("list-keys", "-T", "prefix", key)
			if err != nil {
				return false, false
			}
			return true, strings.HasSuffix(out, " "+send)
		}
		switch bound, ok := sends("b"); {
		case ok:
			return "b"
		case !bound:
			args := append([]string{"bind-key", "-T", "prefix", "b"}, strings.Fields(send)...)
			if _, err := tmux(args...); err == nil {
				return "b"
			}
		}
		if _, ok := sends(name); ok {
			return pfx.Key
		}
		return ""
	}
	return ""
}

func tmux(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tmuxWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", args...).Output()
	return strings.TrimSpace(string(out)), err
}
