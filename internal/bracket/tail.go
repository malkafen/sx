package bracket

import (
	"bytes"
	"time"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// JoinWait limits how long a partial paste marker can hold a standalone key.
const JoinWait = time.Second

// MaxPrefix bounds the read-ahead reserved for CSI parameters.
const MaxPrefix = 64

// Escape is the unambiguous Kitty encoding of a standalone Escape.
const Escape = "\x1b[27u"

// Tail counts a possible split opener, Escape report or UTF-8 encoding
// including its Alt modifier.
func Tail(p []byte) int {
	p, n := afterMouse(p)
	if n > 0 {
		return n
	}
	if n := textTail(p[max(0, len(p)-MaxPrefix-1):]); n > 0 {
		return n
	}
	if n := splitRune(p[max(0, len(p)-utf8.UTFMax):]); n > 0 {
		if start := len(p) - n; start > 0 && p[start-1] == ansi.ESC {
			return n + 1
		}
		return n
	}
	return reportTail(p)
}

func reportTail(p []byte) int {
	for i := len(p) - 1; i >= max(0, len(p)-maxReply); i-- {
		if p[i] != ansi.ESC && p[i] != ansi.CSI {
			continue
		}
		if p[i] == ansi.CSI {
			if _, n := utf8.DecodeLastRune(p[:i+1]); n != 1 {
				return 0
			}
		}
		return controlTail(p, i)
	}
	return 0
}

func splitRune(p []byte) int {
	for j := len(p) - 1; j >= 0; j-- {
		if utf8.RuneStart(p[j]) {
			if !utf8.FullRune(p[j:]) {
				return len(p) - j
			}
			return 0
		}
	}
	return 0
}

func partialAlt(p []byte) bool {
	return len(p) > 1 && p[0] == ansi.ESC && !utf8.FullRune(p[1:])
}

// Expired encodes standalone keys and discards incomplete control sequences.
func Expired(p []byte) []byte {
	if altText(p) {
		return releaseText(p)
	}
	if textTail(p) == len(p) && len(p) > 2 {
		return append(releaseText(p[:len(p)-1]), Escape...)
	}
	return expiredKey(p)
}

func expiredKey(p []byte) []byte {
	switch string(p) {
	case "\x1b":
		return []byte(Escape)
	case "\x1bO":
		return []byte("\x1b[111;4u")
	case "\x1b[O":
		return p
	case "\x1b[[":
		return []byte("\x1b[91;3u[")
	case "\x1b[":
		return []byte("\x1b[91;3u")
	}
	if partialAlt(p) {
		return append([]byte(Escape), p[1:]...)
	}
	if len(p) > 0 && (p[0] == ansi.ESC || p[0] == ansi.CSI) {
		return nil
	}
	return p
}

// Legacy terminals use the same bytes for Alt, Escape and paste. A late
// continuation can still prove a paste, but cannot turn typing into Alt.
const (
	altWait = 20 * time.Millisecond
	keyWait = 250 * time.Millisecond
)

// Prefix holds undecided bytes from one terminal until a marker matches,
// a mismatch resolves the key, or the deadline expires.
type Prefix struct {
	data        []byte
	last, limit time.Time
	split       int
	legacy, alt bool
}

// Hold reserves a nonempty suffix identified by Tail.
func Hold(tail []byte) Prefix {
	now := time.Now()
	alt := bytes.HasPrefix(tail, []byte("\x1b\x1b"))
	if alt {
		tail = tail[1:]
	}
	return Prefix{data: append([]byte(nil), tail...), last: now, limit: now.Add(JoinWait), alt: alt}
}

func (p *Prefix) key() bool {
	return string(p.data) == "\x1b" || string(p.data) == "\x1b[" || string(p.data) == "\x1bO"
}

// Deadline is zero when no input is pending. Growth cannot extend the
// overall deadline, even for a long run of leading zeroes.
func (p *Prefix) Deadline() time.Time {
	if string(p.data) == "\x1b[O" || string(p.data) == "\x1bO" {
		// SS3 and focus loss must not capture ordinary typing.
		return p.last.Add(altWait)
	}
	if altText(p.data) {
		return minDeadline(p.last.Add(uv.DefaultEscTimeout), p.limit)
	}
	if p.key() || p.hasText() {
		return minDeadline(p.last.Add(keyWait), p.limit)
	}
	return p.limit
}

// Expire releases a standalone key and any ordinary bytes typed after it.
func (p *Prefix) Expire() []byte {
	data, split := p.data, p.split
	if split > 0 {
		return p.release(append(Expired(data[:split]), data[split:]...))
	}
	return p.release(Expired(data))
}

// Resume returns resolved input, or nil while the prefix can still grow.
func (p *Prefix) Resume(more []byte) []byte {
	if len(p.data) == 0 || len(more) == 0 {
		return more
	}
	now := time.Now()
	if p.hasText() && now.Before(p.Deadline()) {
		return p.resumeText(more, now)
	}
	if more[0] == ansi.ESC {
		return p.interrupt(more, now)
	}
	if !now.Before(p.Deadline()) {
		return append(p.Expire(), more...)
	}
	return p.extend(more, now)
}

func (p *Prefix) extend(more []byte, now time.Time) []byte {
	if p.split == 0 && p.key() && now.Sub(p.last) >= altWait {
		p.split = len(p.data)
	}
	p.last = now
	p.data = append(p.data, more...)
	if p.incomplete() {
		return nil
	}
	return p.resolve(match(p.data))
}

func (p *Prefix) resolve(n int) []byte {
	if n < 0 {
		return nil
	}
	if n > 0 && report(p.data) > 0 {
		return p.release(p.data)
	}
	if p.split == 0 || bytes.HasPrefix(p.data, []byte(Escape)) {
		if p.alt && legacyAlt(p.data) {
			p.alt = false
			return p.release(append([]byte{ansi.ESC}, p.data...))
		}
		return p.release(p.data)
	}
	if n == 0 {
		return p.Expire()
	}
	data := append([]byte(ansi.BracketedPasteStart), p.data[n:]...)
	return p.release(data)
}

// match returns the opening length, zero on mismatch, or -1 for a fragment.
func match(data []byte) int {
	if n := report(data); n != 0 {
		return n
	}
	if consolePrefix(data) {
		return -1
	}
	if data[0] != ansi.ESC && data[0] != ansi.CSI {
		if !utf8.FullRune(data) {
			return -1
		}
		return 0
	}
	var m Marker
	for i, b := range data {
		if m.Feed(b, false) != 0 {
			return i + 1
		}
		if m.Pending() != i+1 || m.Pending() > MaxPrefix {
			return 0
		}
	}
	return -1
}
