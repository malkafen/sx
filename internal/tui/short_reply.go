package tui

import (
	"bytes"
	"encoding/hex"
	"time"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

// Eight-bit string introducers cannot be Alt keys. UV times them out
// before a slow terminal finishes its reply, so consume them here.
type shortReply struct {
	kind        byte
	until, last time.Time
	esc         bool
	continued   bool
	draining    bool
	clipboard   bool
	heldCR      bool
	held        int
}

func (s *shortReply) resume(src []byte) []byte {
	if s.kind == 0 || len(src) == 0 {
		return src
	}
	if s.esc {
		src = append([]byte{ansi.ESC}, src...)
		s.esc = false
	}
	if s.held > 0 {
		return src
	}
	now := time.Now()
	if s.expired(now) {
		*s = shortReply{}
	} else if s.draining && now.Sub(s.last) < uv.DefaultEscTimeout {
		s.last = now
	} else if s.continued || s.draining {
		// A pause permits a new key, but plain text is still reply data.
		s.draining = false
		s.last = now
		_, ended := s.controlSuffix(src)
		s.continued = !ended
	}
	return src
}

// Scheduler delays can push a burst past the reply deadline. Only
// allow closely spaced fragments, and cap even uninterrupted input.
func (s *shortReply) expired(now time.Time) bool {
	if !now.After(s.until) {
		return false
	}
	return !s.continued && !s.draining || now.Sub(s.last) >= 200*time.Millisecond || now.Sub(s.until) >= time.Second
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

const replyKeyPrefix = "\x9e\xffk"

// A control key can be part of a split reply. UV holds ambiguous bytes
// in a C1 PM for one escape timeout. Never extend the window on new
// reads. A terminator closes the PM silently, a key releases it once.
func (s *shortReply) holdKey(dst, src []byte) ([]byte, []byte) {
	if !s.continued || len(src) == 0 {
		return dst, src
	}
	if s.held > 0 {
		return s.resumeKey(dst, src)
	}
	i := bytes.IndexFunc(src, unicode.IsControl)
	if i < 0 || !replyKey(src[i]) || !utf8.Valid(src[:i]) {
		return dst, src
	}
	return s.holdText(dst, src[i:])
}

func (s *shortReply) resumeKey(dst, src []byte) ([]byte, []byte) {
	if time.Since(s.last) >= uv.DefaultEscTimeout {
		return s.releaseKey(dst), src
	}
	if _, ended := s.controlSuffix(src); ended {
		return s.discardHeld(dst), src
	}
	return s.holdText(dst, src)
}

func (s *shortReply) discardHeld(dst []byte) []byte {
	if s.held > 0 {
		dst = append(dst, ansi.PM, ansi.ST)
	}
	s.held, s.continued = 0, false
	return dst
}

// Only the ambiguous prefix counts toward the limit. A following key
// or paste can arrive in the same read, including an eight-bit CSI.
func replyKeyBytes(text []byte) int {
	for i := 0; i < len(text); {
		b, n := utf8.DecodeRune(text[i:])
		if b == ansi.ESC || b == 3 || b == utf8.RuneError && n == 1 {
			return i
		}
		i += n
	}
	return len(text)
}

func (s *shortReply) resumePayload(c *pasteControl, src []byte, ended bool) {
	s.clipboard = clipboardReply(c.typing, src)
	// The first read may have included the header and the first line up to CR.
	s.draining = !ended && s.clipboard && c.lastCR && src[0] == '\n' &&
		s.last.Sub(c.last) < uv.DefaultEscTimeout
	s.continued = !ended && !s.draining
}

func clipboardReply(prefix, src []byte) bool {
	rest, ok := bytes.CutPrefix([]byte("\x1b]52;"), prefix)
	return ok && bytes.HasPrefix(src, rest)
}

// OSC 52 data can wrap between Base64 lines. A lone CR can still be
// Enter, so wait for LF even when the pair spans two reads.
func (s *shortReply) wrappedClipboard(text []byte) bool {
	if !s.clipboard || len(text) == 0 {
		return false
	}
	split := s.held > 0 && s.heldCR && text[0] == '\n'
	s.heldCR = text[len(text)-1] == '\r'
	return split || bytes.Contains(text, []byte("\r\n"))
}

func (s *shortReply) holdText(dst, src []byte) ([]byte, []byte) {
	text := bytes.TrimSuffix(src, []byte{ansi.ESC})
	// A long reply with embedded line breaks must not become typing
	// when the bounded key probe fills up.
	n := replyKeyBytes(text)
	if s.held+n > maxLegacyInput || s.wrappedClipboard(text[:n]) {
		s.draining = true
		s.last = time.Now()
		return s.discardHeld(dst), src
	}
	if n < len(text) {
		return s.releaseKey(dst), src
	}
	if s.held == 0 {
		dst = append(dst, replyKeyPrefix...)
	}
	s.esc = len(src) != len(text)
	s.held += len(text)
	// UV would treat a UTF-8 continuation byte equal to ST as a terminator.
	return hex.AppendEncode(dst, text), nil
}

func (s *shortReply) releaseKey(dst []byte) []byte {
	if s.held > 0 {
		dst = append(dst, altBoundary...)
	}
	*s = shortReply{}
	return dst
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

// Probe a copy. A control byte inside a completed reply belongs to
// its payload. In an unfinished reply the same byte can be a new key.
func (s shortReply) controlSuffix(src []byte) (key, ended bool) {
	s.continued = false
	for len(src) > 0 {
		b := src[0]
		if b == ansi.ESC {
			return key, len(src) > 1 && s.end(src) > 0
		}
		_, n := utf8.DecodeRune(src)
		if s.payload(b, n == 1) == 0 {
			return key, false
		}
		if s.kind == 0 {
			return key, true
		}
		key = key || replyKey(b)
		src = src[n:]
	}
	return key, false
}

// UV interrupts a pending reply on DEL or a control key. Escape and
// the bytes that cancel or terminate the string are handled separately.
func replyKey(b byte) bool {
	switch b {
	case ansi.ESC, ansi.BEL, ansi.CAN, ansi.SUB:
		return false
	}
	return b < ansi.SP || b == ansi.DEL
}

func (s *shortReply) payload(b byte, c1 bool) int {
	switch {
	case b == 3 || b == ansi.CSI && c1 || s.continued && replyKey(b):
		*s = shortReply{}
		return 0
	case b == ansi.ST && c1, b == ansi.CAN, b == ansi.SUB, b == ansi.BEL && s.kind == ansi.OSC:
		*s = shortReply{}
	}
	return 1
}
