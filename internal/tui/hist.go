package tui

import (
	"encoding/binary"
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// histLine is a line of the history packed: a uv.Cell takes over 100 bytes
// with pointers for the garbage collector to scan, a packed printable ASCII
// cell one byte. cells is a run of
//
//	opStyle, n, style   the style (n bytes) of the cells that follow
//	0x20…0x7e           a cell of width 1 with this character
//	opCell, w, n, s     a cell of width w with n bytes of content s
//
// with n a uvarint and w a varint; cells before the first opStyle have no
// style. A style refers to its link in links, which keeps the emulator's
// strings: one long link on many lines is not copied into each.
type histLine struct {
	cells string
	links []uv.Link
}

const (
	opStyle = iota
	opCell
)

// Color kinds of a packed style: the types the emulator sets, each restored
// as the same type, and other colors restored as color.RGBA64.
const (
	colNone = iota
	colBasic
	colIndexed
	colRGBA
	colCMYK
	colAlpha16
	colOther
)

func packLine(l uv.Line) histLine {
	var h histLine
	b := make([]byte, 0, len(l)+16)
	var prev *uv.Cell
	for i := range l {
		c := &l[i]
		if prev == nil && !plain(c) || prev != nil && !sameStyle(prev, c) {
			var st []byte
			if !plain(c) {
				link := h.linkIndex(c.Link)
				st = packStyle(make([]byte, 0, 32), &c.Style, link)
			}
			b = append(b, opStyle)
			b = binary.AppendUvarint(b, uint64(len(st)))
			b = append(b, st...)
		}
		prev = c
		b = appendCell(b, c)
	}
	h.cells = string(b)
	return h
}

func (h *histLine) linkIndex(link uv.Link) int {
	if link == (uv.Link{}) {
		return 0
	}
	if n := len(h.links); n == 0 || h.links[n-1] != link {
		h.links = append(h.links, link)
	}
	return len(h.links)
}

func appendCell(b []byte, c *uv.Cell) []byte {
	if c.Width == 1 && len(c.Content) == 1 && c.Content[0] >= 0x20 && c.Content[0] <= 0x7e {
		return append(b, c.Content[0])
	}
	b = append(b, opCell)
	b = binary.AppendVarint(b, int64(c.Width))
	b = binary.AppendUvarint(b, uint64(len(c.Content)))
	return append(b, c.Content...)
}

func plain(c *uv.Cell) bool {
	s := &c.Style
	return s.Fg == nil && s.Bg == nil && s.UnderlineColor == nil && s.Underline == 0 && s.Attrs == 0 &&
		c.Link == (uv.Link{})
}

func sameStyle(a, b *uv.Cell) bool {
	x, y := &a.Style, &b.Style
	return x.Attrs == y.Attrs && x.Underline == y.Underline && a.Link == b.Link &&
		sameColor(x.Fg, y.Fg) && sameColor(x.Bg, y.Bg) && sameColor(x.UnderlineColor, y.UnderlineColor)
}

// sameColor compares colors as packColor packs them; == alone could panic
// on a color type that is not comparable.
func sameColor(a, b color.Color) bool {
	switch a.(type) {
	case nil, ansi.BasicColor, ansi.IndexedColor, color.RGBA, color.CMYK, color.Alpha16:
		return a == b
	}
	switch b.(type) {
	case nil, ansi.BasicColor, ansi.IndexedColor, color.RGBA, color.CMYK, color.Alpha16:
		return false
	}
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

// packStyle: link is the 1-based index in the line's links, 0 for none.
func packStyle(b []byte, s *uv.Style, link int) []byte {
	b = append(b, byte(s.Underline), s.Attrs)
	b = packColor(b, s.Fg)
	b = packColor(b, s.Bg)
	b = packColor(b, s.UnderlineColor)
	return binary.AppendUvarint(b, uint64(link))
}

func packColor(b []byte, c color.Color) []byte {
	switch c := c.(type) {
	case nil:
		return append(b, colNone)
	case ansi.BasicColor:
		return append(b, colBasic, byte(c))
	case ansi.IndexedColor:
		return append(b, colIndexed, byte(c))
	case color.RGBA:
		return append(b, colRGBA, c.R, c.G, c.B, c.A)
	case color.CMYK:
		return append(b, colCMYK, c.C, c.M, c.Y, c.K)
	case color.Alpha16:
		return binary.BigEndian.AppendUint16(append(b, colAlpha16), c.A)
	}
	r, g, bl, a := c.RGBA()
	b = append(b, colOther)
	for _, v := range [...]uint32{r, g, bl, a} {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

// unpack reads packed bytes; the contents of the cells share p.
type unpack struct {
	p string
	i int
}

func (u *unpack) byte() byte {
	c := u.p[u.i]
	u.i++
	return c
}

func (u *unpack) uvarint64() uint64 {
	var v uint64
	for shift := 0; ; shift += 7 {
		c := u.byte()
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v
		}
	}
}

func (u *unpack) uvarint() int { return int(u.uvarint64()) }

func (u *unpack) varint() int {
	v := u.uvarint64()
	return int(int64(v>>1) ^ -int64(v&1))
}

func (u *unpack) str() string {
	n := u.uvarint()
	s := u.p[u.i : u.i+n]
	u.i += n
	return s
}

func (u *unpack) u16() uint16 {
	return uint16(u.byte())<<8 | uint16(u.byte())
}

func (h histLine) unpack() uv.Line {
	p := h.cells
	n := 0
	for u := (unpack{p: p}); u.i < len(p); n++ {
		switch u.byte() {
		case opStyle:
			u.str()
			n--
		case opCell:
			u.varint()
			u.str()
		}
	}
	l := make(uv.Line, 0, n)
	var style uv.Style
	var link uv.Link
	for u := (unpack{p: p}); u.i < len(p); {
		switch u.byte() {
		case opStyle:
			style, link = h.style(u.str())
		case opCell:
			w := u.varint()
			l = append(l, uv.Cell{Content: u.str(), Width: w, Style: style, Link: link})
		default:
			l = append(l, uv.Cell{Content: p[u.i-1 : u.i], Width: 1, Style: style, Link: link})
		}
	}
	return l
}

func (h histLine) style(p string) (s uv.Style, l uv.Link) {
	if p == "" {
		return s, l
	}
	u := unpack{p: p}
	s.Underline = uv.Underline(u.byte())
	s.Attrs = u.byte()
	s.Fg = u.color()
	s.Bg = u.color()
	s.UnderlineColor = u.color()
	if i := u.uvarint(); i > 0 {
		l = h.links[i-1]
	}
	return s, l
}

func (u *unpack) color() color.Color {
	switch u.byte() {
	case colBasic:
		return ansi.BasicColor(u.byte())
	case colIndexed:
		return ansi.IndexedColor(u.byte())
	case colRGBA:
		return color.RGBA{u.byte(), u.byte(), u.byte(), u.byte()}
	case colCMYK:
		return color.CMYK{u.byte(), u.byte(), u.byte(), u.byte()}
	case colAlpha16:
		return color.Alpha16{u.u16()}
	case colOther:
		return color.RGBA64{u.u16(), u.u16(), u.u16(), u.u16()}
	}
	return nil
}
