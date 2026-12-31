package tui

import "testing"

func TestPadWidth(t *testing.T) {
	const link = "\x1b]8;;https://example.com\x1b\\X\x1b]8;;\x1b\\"
	for _, tc := range []struct {
		text  string
		width int
		want  string
	}{
		{"", 2, "  "},
		{"abc", 0, ""},
		{"a\tb\rc", 4, "a\tb\rc "},
		{"e\u0301界", 3, "e\u0301界"},
		{"👩‍💻", 3, "👩‍💻 "},
		{"a界b", 3, "a… "},
		{"\x1b[31mab\x1b[0m", 1, "\x1b[31m…\x1b[0m"},
		{"\x1b[42m  \x1b[m", 3, "\x1b[42m  \x1b[m "},
		{link, 2, link + " "},
		{"a\nbc", 3, "a\nbc "},
		{"a\nbc", 2, "a\n… "},
	} {
		if got := pad(tc.text, tc.width); got != tc.want {
			t.Errorf("pad(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}
