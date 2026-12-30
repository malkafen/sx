package tui

import (
	"image/color"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestPackLine(t *testing.T) {
	bold := uv.Style{Attrs: uv.AttrBold, Fg: ansi.Red}
	all := uv.Style{
		Fg: color.RGBA{1, 2, 3, 255}, Bg: ansi.IndexedColor(200), UnderlineColor: color.CMYK{4, 5, 6, 7},
		Underline: uv.UnderlineCurly, Attrs: uv.AttrItalic | uv.AttrReverse,
	}
	link := uv.Link{URL: "https://example.com", Params: "id=1"}
	for _, l := range []uv.Line{
		{},
		{{Content: "a", Width: 1}, {Content: " ", Width: 1}, {Content: "~", Width: 1}},
		{{Content: "世", Width: 2}, {}, {Content: "e\u0301", Width: 1}, {Content: "\x00\x01\xff", Width: 300}, {Content: "w", Width: 1 << 62}, {Content: "v", Width: -1 << 62}},
		{{Content: "x", Width: 1, Style: bold}, {Content: "y", Width: 1, Style: bold}, {Content: "z", Width: 1}},
		{{Content: "l", Width: 1, Style: all, Link: link}, {Content: "m", Width: 1, Link: link}, {Content: "n", Width: 1}},
		{{Content: "a", Width: 1, Style: uv.Style{Fg: ansi.BasicColor(1)}}, {Content: "b", Width: 1, Style: uv.Style{Fg: ansi.IndexedColor(1)}}},
		{{Content: "t", Width: 1, Style: uv.Style{Bg: color.Transparent, Fg: color.RGBA64{1, 2, 3, 4}}}},
	} {
		if got := packLine(l).unpack(); !reflect.DeepEqual(got, l) {
			t.Errorf("packLine(%q).unpack() =\n%v\nwant\n%v", l.Render(), got, l)
		}
	}
}

func TestPackLineRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	colors := []color.Color{nil, ansi.Red, ansi.IndexedColor(99), color.RGBA{9, 8, 7, 255}, color.CMYK{1, 2, 3, 4}}
	links := []uv.Link{{}, {URL: "https://example.com/a"}, {URL: "https://example.com/b", Params: "id=b"}}
	contents := []string{"a", " ", "\x00", "\x01", "é", "世", "", "\ufffd", "\x7f"}
	for range 2000 {
		l := make(uv.Line, r.IntN(30))
		for i := range l {
			l[i] = uv.Cell{
				Content: contents[r.IntN(len(contents))], Width: r.IntN(3),
				Style: uv.Style{Fg: colors[r.IntN(len(colors))], Bg: colors[r.IntN(len(colors))], Attrs: uint8(r.IntN(2))},
				Link:  links[r.IntN(len(links))],
			}
		}
		if got := packLine(l).unpack(); !reflect.DeepEqual(got, l) {
			t.Fatalf("packLine(%v).unpack() = %v", l, got)
		}
	}
}

func TestPackLineSize(t *testing.T) {
	l := make(uv.Line, 200)
	for i := range l {
		l[i] = uv.Cell{Content: "a", Width: 1}
	}
	if h := packLine(l); len(h.cells) != 200 || h.links != nil {
		t.Errorf("200 ASCII cells packed to %d bytes and %d links, want 200 and none", len(h.cells), len(h.links))
	}

	link := uv.Link{URL: "https://example.com/" + strings.Repeat("x", 100<<10)}
	for i := range l {
		l[i].Link = link
	}
	h := packLine(l)
	if len(h.cells) > 300 || len(h.links) != 1 || unsafe.StringData(h.links[0].URL) != unsafe.StringData(link.URL) {
		t.Errorf("a long link packed to %d bytes and %d links, not shared", len(h.cells), len(h.links))
	}
	if got := h.unpack(); cap(got) != len(l) {
		t.Errorf("unpacked into a line of capacity %d, want %d", cap(got), len(l))
	}
}

func TestPackLineStyleRuns(t *testing.T) {
	a := uv.Link{URL: "https://example.com", Params: "id=a"}
	b := uv.Link{URL: a.URL, Params: "id=b"}
	bold := uv.Style{Attrs: uv.AttrBold}
	h := packLine(uv.Line{
		{Content: "p", Width: 1},
		{Content: "a", Width: 1, Link: a},
		{Content: "b", Width: 1, Link: a},
		{Content: "c", Width: 1, Link: a, Style: bold},
		{Content: "d", Width: 1},
		{Content: "e", Width: 1},
		{Content: "f", Width: 1, Link: a},
		{Content: "g", Width: 1, Link: b},
		{Content: "h", Width: 1, Link: a},
		{Content: "i", Width: 1, Style: bold},
	})
	want := []byte{
		'p',
		opStyle, 6, 0, 0, colNone, colNone, colNone, 1, 'a', 'b',
		opStyle, 6, 0, uv.AttrBold, colNone, colNone, colNone, 1, 'c',
		opStyle, 0, 'd', 'e',
		opStyle, 6, 0, 0, colNone, colNone, colNone, 1, 'f',
		opStyle, 6, 0, 0, colNone, colNone, colNone, 2, 'g',
		opStyle, 6, 0, 0, colNone, colNone, colNone, 3, 'h',
		opStyle, 6, 0, uv.AttrBold, colNone, colNone, colNone, 0, 'i',
	}
	if h.cells != string(want) {
		t.Errorf("packed cells = % x, want % x", h.cells, want)
	}
	if links := []uv.Link{a, b, a}; !reflect.DeepEqual(h.links, links) {
		t.Errorf("links = %+v, want %+v", h.links, links)
	}
}
