package tui

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
)

func safeLink(link uv.Link) uv.Link {
	if strings.ContainsFunc(link.URL, unicode.IsControl) || strings.ContainsFunc(link.Params, unicode.IsControl) {
		return uv.Link{}
	}
	link.URL = escapeST(link.URL)
	link.Params = escapeST(link.Params)
	return link
}

// x/ansi width and clipping treat 0x9c inside UTF-8 as an OSC terminator.
// Escape the affected code points without double-escaping existing URI escapes.
func escapeST(s string) string {
	if !strings.Contains(s, "\x9c") {
		return s
	}
	var out strings.Builder
	for len(s) > 0 {
		_, n := utf8.DecodeRuneInString(s)
		piece := s[:n]
		if strings.Contains(piece, "\x9c") {
			piece = url.PathEscape(piece)
		}
		out.WriteString(piece)
		s = s[n:]
	}
	return out.String()
}

func safeRow(line uv.Line) {
	var last, clean uv.Link
	for x := range line {
		c := &line[x]
		safeText(c)
		if c.Link.IsZero() {
			continue
		}
		if c.Link != last {
			last = c.Link
			clean = safeLink(last)
		}
		c.Link = clean
	}
}
