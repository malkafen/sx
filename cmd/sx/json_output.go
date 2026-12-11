package main

import (
	"encoding/json"
	"io"
	"unicode/utf8"
)

const outputChunkSize = 32 * 1024

type outputChunks struct {
	parts [][]byte
}

func (c *outputChunks) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		if len(c.parts) == 0 || len(c.parts[len(c.parts)-1]) == outputChunkSize {
			c.parts = append(c.parts, make([]byte, 0, outputChunkSize))
		}
		i := len(c.parts) - 1
		count := min(len(p), outputChunkSize-len(c.parts[i]))
		c.parts[i] = append(c.parts[i], p[:count]...)
		p = p[count:]
	}
	return n, nil
}

func writeJSONResult(w io.Writer, r *runResult) error {
	header := struct {
		Host       string `json:"host"`
		Exit       int    `json:"exit"`
		DurationMs int64  `json:"duration_ms"`
		TimedOut   bool   `json:"timed_out,omitempty"`
		Truncated  bool   `json:"truncated,omitempty"`
		Error      string `json:"error,omitempty"`
	}{r.Host, r.Exit, r.DurationMs, r.TimedOut, r.Truncated, r.Error}
	b, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err = w.Write(b[:len(b)-1]); err != nil {
		return err
	}
	if _, err = io.WriteString(w, `,"stdout":`); err != nil {
		return err
	}
	if err = writeJSONString(w, r.outData, r.Stdout); err != nil {
		return err
	}
	if _, err = io.WriteString(w, `,"stderr":`); err != nil {
		return err
	}
	if err = writeJSONString(w, r.errData, r.Stderr); err != nil {
		return err
	}
	_, err = io.WriteString(w, "}")
	return err
}

func writeJSONString(w io.Writer, c *outputChunks, fallback string) error {
	if _, err := io.WriteString(w, `"`); err != nil {
		return err
	}
	buf := make([]byte, 0, outputChunkSize)
	flush := func() error {
		if len(buf) == 0 {
			return nil
		}
		n, err := w.Write(buf)
		if err == nil && n != len(buf) {
			err = io.ErrShortWrite
		}
		buf = buf[:0]
		return err
	}
	writePart := func(p []byte) error {
		const hex = "0123456789abcdef"
		for i := 0; i < len(p); {
			if cap(buf)-len(buf) < 6 {
				if err := flush(); err != nil {
					return err
				}
			}
			c := p[i]
			if c < utf8.RuneSelf {
				switch c {
				case '\\', '"':
					buf = append(buf, '\\', c)
				case '\n':
					buf = append(buf, '\\', 'n')
				case '\r':
					buf = append(buf, '\\', 'r')
				case '	':
					buf = append(buf, '\\', 't')
				case '\b':
					buf = append(buf, '\\', 'b')
				case '\f':
					buf = append(buf, '\\', 'f')
				default:
					if c < 0x20 || c == '<' || c == '>' || c == '&' {
						buf = append(buf, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
					} else {
						buf = append(buf, c)
					}
				}
				i++
				continue
			}
			r, n := utf8.DecodeRune(p[i:])
			switch {
			case r == utf8.RuneError && n == 1:
				buf = append(buf, 0xef, 0xbf, 0xbd)
			case r == '\u2028':
				buf = append(buf, `\u2028`...)
			case r == '\u2029':
				buf = append(buf, `\u2029`...)
			default:
				buf = append(buf, p[i:i+n]...)
			}
			i += n
		}
		return nil
	}
	if c == nil {
		if err := writePart([]byte(fallback)); err != nil {
			return err
		}
	} else {
		var held []byte
		var combined [outputChunkSize + 4]byte
		for _, p := range c.parts {
			if len(held) > 0 {
				n := copy(combined[:], held)
				n += copy(combined[n:], p)
				p = combined[:n]
				held = nil
			}
			end := len(p) - partial(p)
			if err := writePart(p[:end]); err != nil {
				return err
			}
			held = append(held, p[end:]...)
		}
		if err := writePart(held); err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	_, err := io.WriteString(w, `"`)
	return err
}
