package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type text struct {
	ttl   string
	lines []string
	top   int
	h     int // window height seen by the last view
}

func (t *text) title() string { return t.ttl }
func (t *text) hints() string { return "↑↓ j k · pgup pgdn ^u ^d · g G scroll · esc q close" }

// maxTop is the first line at which the last line is at the bottom.
func (t *text) maxTop() int { return max(0, len(t.lines)-t.h) }

func (t *text) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if cmd, ok := eachRune(m, t, k); ok {
		return cmd
	}
	switch key := qwerty(k).String(); key {
	case "esc", "enter", "q", "?", "ctrl+c":
		m.close(t)
	default:
		t.scrollKey(key)
	}
	return nil
}

func (t *text) scrollKey(key string) {
	page := max(1, t.h)
	switch key {
	case "up", "k", "ctrl+k":
		t.top = max(0, t.top-1)
	case "down", "j", "ctrl+j":
		t.top = min(t.maxTop(), t.top+1)
	case "pgup", "b", "ctrl+b":
		t.top = max(0, t.top-page)
	case "pgdown", " ", "f", "ctrl+f":
		t.top = min(t.maxTop(), t.top+page)
	case "ctrl+u":
		t.top = max(0, t.top-max(1, page/2))
	case "ctrl+d":
		t.top = min(t.maxTop(), t.top+max(1, page/2))
	case "home", "g":
		t.top = 0
	case "end", "G":
		t.top = t.maxTop()
	}
}

func (t *text) view(w, h int) []string {
	t.h = h
	t.top = min(t.top, t.maxTop())
	lines := t.lines[t.top:]
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func textLines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }
