package tui

import (
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

// Eight-bit string introducers cannot be Alt keys. UV times them out
// before a slow terminal finishes its reply, so consume them here.
type shortReply struct {
	kind  byte
	until time.Time
	esc   bool
}

func (s *shortReply) resume(src []byte) []byte {
	if s.kind == 0 || len(src) == 0 {
		return src
	}
	if s.esc {
		src = append([]byte{ansi.ESC}, src...)
		s.esc = false
	}
	if time.Now().After(s.until) {
		*s = shortReply{}
	}
	return src
}

func (r *pasteReader) discardReply(src []byte) int {
	s := &r.short
	b := src[0]
	if s.kind == 0 {
		if r.control.kind != 0 || r.control.esc || !r.marker.C1() {
			return 0
		}
		switch b {
		case ansi.DCS, ansi.OSC, ansi.SOS, ansi.PM, ansi.APC:
			s.kind, s.until = b, time.Now().Add(time.Second)
			return 1
		}
		return 0
	}
	if b == ansi.ESC {
		r.marker = bracket.Marker{}
		n := s.end(src)
		if n == 0 {
			r.marker.Feed(b, false)
		}
		return n
	}
	return s.payload(b, r.marker.C1())
}

func (s *shortReply) end(src []byte) int {
	if len(src) == 1 {
		s.esc = true
		return 1
	}
	*s = shortReply{}
	if src[1] == '\\' {
		return 2
	}
	if splitEnd(src) {
		return len(bracket.Escape) + 1
	}
	return 0
}

func (s *shortReply) payload(b byte, c1 bool) int {
	switch {
	case b == 3 || b == ansi.CSI && c1:
		*s = shortReply{}
		return 0
	case b == ansi.ST && c1, b == ansi.CAN, b == ansi.SUB, b == ansi.BEL && s.kind == ansi.OSC:
		*s = shortReply{}
	}
	return 1
}
