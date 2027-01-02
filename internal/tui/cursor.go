package tui

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var cellRe = regexp.MustCompile("\x1b_sxc;([0-6])(;1)?\x1b\\\\")

func continuationMark(shape int) string {
	return "\x1b_sxc;" + strconv.Itoa(shape) + ";1\x1b\\"
}

// The zero-width mark follows a cell through clipping and pane layout.
func cellMark(shape int) string {
	return "\x1b_sxc;" + strconv.Itoa(shape) + "\x1b\\"
}

func withCursor(s string) tea.View {
	loc := cellRe.FindStringSubmatchIndex(s)
	if loc == nil {
		return tea.NewView(s)
	}
	head := s[:loc[0]]
	y := strings.Count(head, "\n")
	x := ansi.StringWidth(head[strings.LastIndex(head, "\n")+1:])
	shape := int(s[loc[2]] - '0')
	if loc[4] >= 0 {
		x++
	}
	v := tea.NewView(cellRe.ReplaceAllString(s, ""))
	v.Cursor = tea.NewCursor(x, y)
	// Bubble Tea encodes a steady shape as 2*(shape+1). DECSCUSR 0
	// selects the user's terminal default, before the explicit block styles.
	v.Cursor.Shape = tea.CursorShape((shape+1)/2 - 1)
	v.Cursor.Blink = shape%2 == 1
	return v
}

func setInputWidth(in *textinput.Model, width int) {
	if in.Width() == width {
		return
	}
	// SetWidth alone doesn't recompute the visible range.
	pos := in.Position()
	in.SetWidth(width)
	in.CursorEnd()
	if pos != in.Position() {
		in.SetCursor(pos)
	}
}

func newInput() textinput.Model {
	in := textinput.New()
	in.SetVirtualCursor(false)
	styles := in.Styles()
	styles.Focused.Placeholder = lipgloss.NewStyle().Foreground(uiColor(240, 8))
	styles.Blurred.Placeholder = styles.Focused.Placeholder
	styles.Focused.Prompt = styles.Focused.Text
	styles.Blurred.Prompt = styles.Focused.Text
	styles.Blurred.Text = styles.Focused.Text
	in.SetStyles(styles)
	return in
}

func inputView(in textinput.Model) string {
	styles := in.Styles().Blurred
	if in.Focused() {
		styles = in.Styles().Focused
	}
	prompt := styles.Prompt.Render(in.Prompt)
	in.Prompt = ""
	value := in.Value()
	if value == "" && in.Placeholder != "" {
		return inputPlaceholder(in, prompt, styles.Placeholder)
	}
	in.SetStyles(textinput.Styles{})
	c := in.Cursor()
	if c == nil {
		return prompt + in.View()
	}
	if in.EchoMode == textinput.EchoNormal && in.Position() < len(value) && len(value) == utf8.RuneCountInString(value) {
		return prompt + markInput(in.View(), c.X)
	}
	return prompt + inputWindow(in, c.X)
}

// Bubbles scrolls by rune. Use its column as a scroll hint, but clip
// only complete graphemes from the full, already masked rendering.
func inputWindow(in textinput.Model, column int) string {
	width, pos := in.Width(), in.Position()
	in.SetWidth(0)
	in.SetCursor(pos)
	x := in.Cursor().X
	in.CursorEnd()
	full := strings.TrimSuffix(in.View(), " ")
	cells := ansi.StringWidth(full)
	if pos == in.Position() {
		x, column = cells, width
	}
	x = min(x, cells)
	if width <= 0 {
		return markInput(full+strings.Repeat(" ", max(0, x+1-cells)), x)
	}
	left := min(x-column, cells-width)
	for left > 0 {
		cluster, w := ansi.FirstGraphemeCluster(full, ansi.GraphemeWidth)
		if w > x {
			break
		}
		full = full[len(cluster):]
		left -= w
		x -= w
	}
	v, used := inputPrefix(full, width+1)
	return markInput(v+strings.Repeat(" ", width+1-used), x)
}

func inputPrefix(s string, width int) (string, int) {
	end, cells := 0, 0
	for end < len(s) {
		cluster, w := ansi.FirstGraphemeCluster(s[end:], ansi.GraphemeWidth)
		if cells+w > width {
			break
		}
		end += len(cluster)
		cells += w
	}
	return s[:end], cells
}

func markInput(v string, x int) string {
	head, cells := inputPrefix(v, x)
	mark := cellMark(0)
	// A marker between a base character and VS16 breaks the grapheme.
	if cells < x {
		mark = continuationMark(0)
	}
	return head + mark + v[len(head):]
}

func inputPlaceholder(in textinput.Model, prompt string, style lipgloss.Style) string {
	if in.Focused() {
		prompt += cellMark(0)
	}
	width := max(1, in.Width()-ansi.StringWidth(prompt))
	if width == 1 {
		first, _ := ansi.FirstGraphemeCluster(in.Placeholder, ansi.GraphemeWidth)
		return prompt + style.Render(first)
	}
	return prompt + style.Render(ansi.Truncate(in.Placeholder, width, "…"))
}
