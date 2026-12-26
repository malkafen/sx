package main

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

// capWriter passes on the first left bytes, cut at a UTF-8 character, and
// drops the rest without an error, so the command is not stopped. The
// unfinished character at the end of a write waits for the next one or
// close, so a cut never splits it.
type capWriter struct {
	w    io.Writer
	left int64
	held []byte
	cut  bool
	last byte // the last byte passed on
}

func (c *capWriter) Write(p []byte) (int, error) {
	if c.cut && len(c.held) == 0 {
		return len(p), nil
	}
	q := p
	if len(c.held) > 0 {
		q = append(c.held, p...)
		c.held = nil
	}
	n := int(min(c.left, int64(len(q))))
	c.cut = n < len(q)
	if k := partial(q[:n]); k > 0 {
		// Bytes past the limit may complete a rune or reveal malformed input.
		tail := q[n-k:]
		if !utf8.FullRune(tail) {
			c.held = bytes.Clone(tail)
			n -= k
		} else if _, size := utf8.DecodeRune(tail); size > k {
			n -= k
		}
	}
	return len(p), c.pass(q[:n])
}

func (c *capWriter) pass(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	c.left -= int64(len(b))
	c.last = b[len(b)-1]
	_, err := c.w.Write(b)
	return err
}

func (c *capWriter) close() {
	_ = c.pass(c.held[:min(c.left, int64(len(c.held)))])
	c.held = nil
}

// partial is the length of an unfinished UTF-8 character at the end of b.
func partial(b []byte) int {
	for i := len(b) - 1; i >= max(0, len(b)-utf8.UTFMax+1); i-- {
		if utf8.RuneStart(b[i]) {
			if utf8.FullRune(b[i:]) {
				return 0
			}
			return len(b) - i
		}
	}
	return 0
}

// capped wraps stdout and stderr in capWriters of limit bytes (none for 0).
// done passes on what they hold and tells what was cut, with a newline in
// front when stderr did not end with one.
func capped(limit int64, stdout, stderr io.Writer) (out, errOut io.Writer, done func() string) {
	if limit <= 0 {
		return stdout, stderr, func() string { return "" }
	}
	o, e := &capWriter{w: stdout, left: limit}, &capWriter{w: stderr, left: limit}
	return o, e, func() string {
		o.close()
		e.close()
		var which []string
		if o.cut {
			which = append(which, "stdout")
		}
		if e.cut {
			which = append(which, "stderr")
		}
		if len(which) == 0 {
			return ""
		}
		nl := ""
		if e.last != 0 && e.last != '\n' {
			nl = "\n"
		}
		return fmt.Sprintf("%ssx: %s cut at %s", nl, strings.Join(which, " and "), sizeText(limit))
	}
}

// lineWriter writes whole lines with a prefix; lines of several writers
// sharing mu do not mix. Write never fails, since an error would stop the
// remote command; err keeps the first one.
type lineWriter struct {
	mu    *sync.Mutex
	w     io.Writer
	pfx   string
	buf   []byte
	split bool
	err   error
}

func (l *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	if l.buf == nil {
		l.buf = make([]byte, 0, 65536)
	}
	for len(p) > 0 {
		space := 65536 - len(l.buf)
		if i := bytes.IndexByte(p[:min(len(p), space+1)], '\n'); i >= 0 {
			l.buf = append(l.buf, p[:i]...)
			line := bytes.TrimSuffix(l.buf, []byte{'\r'})
			if !l.split || len(line) > 0 {
				l.emitChunk(line)
			}
			l.buf = l.buf[:0]
			l.split = false
			p = p[i+1:]
			continue
		}
		part := p[:min(len(p), space)]
		l.buf = append(l.buf, part...)
		p = p[len(part):]
		if len(l.buf) == 65536 {
			// A trailing CR may be half of a CRLF split across writes.
			if len(p) == 0 && l.buf[len(l.buf)-1] == '\r' {
				break
			}
			end := len(l.buf) - partial(l.buf)
			l.emitChunk(l.buf[:end])
			copy(l.buf, l.buf[end:])
			l.buf = l.buf[:len(l.buf)-end]
			l.split = true
		}
	}
	return n, nil
}

func (l *lineWriter) emitChunk(line []byte) {
	if _, ok := l.w.(*pipeWriter); !ok {
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	_, err := fmt.Fprintf(l.w, "%s%s\n", l.pfx, line)
	l.err = cmp.Or(l.err, err)
}

func (l *lineWriter) flush() {
	if len(l.buf) > 0 {
		l.emitChunk(l.buf)
		l.buf = nil
	}
}
