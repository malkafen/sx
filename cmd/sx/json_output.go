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

func writeJSONResult(w io.Writer, r *runResult, pretty bool) error {
	open, sep, colon, close := "{", ",", ":", "}"
	if pretty {
		open, sep, colon, close = "  {\n    ", ",\n    ", ": ", "\n  }"
	}
	var writeErr error
	write := func(s string) {
		if writeErr == nil {
			var n int
			n, writeErr = io.WriteString(w, s)
			if writeErr == nil && n != len(s) {
				writeErr = io.ErrShortWrite
			}
		}
	}
	value := func(v any) {
		if writeErr == nil {
			var b []byte
			b, writeErr = json.Marshal(v)
			if writeErr == nil {
				write(string(b))
			}
		}
	}
	field := func(name string) { write(sep + `"` + name + `"` + colon) }
	if len(r.hosts) > 0 {
		write(open + `"count"` + colon)
		value(len(r.hosts))
		field("hosts")
		value(r.hosts)
	} else {
		write(open + `"host"` + colon)
		value(r.Host)
	}
	field("exit")
	value(r.Exit)
	field("stdout")
	if writeErr == nil {
		writeErr = writeJSONString(w, r.outData, r.Stdout)
	}
	field("stderr")
	if writeErr == nil {
		writeErr = writeJSONString(w, r.errData, r.Stderr)
	}
	if len(r.hosts) == 0 {
		field("duration_ms")
		value(r.DurationMs)
	}
	if r.TimedOut {
		field("timed_out")
		write("true")
	}
	if r.Truncated {
		field("truncated")
		write("true")
	}
	if r.Error != "" {
		field("error")
		value(r.Error)
	}
	if r.ErrorKind != "" {
		field("error_kind")
		value(r.ErrorKind)
	}
	if r.Stage != "" {
		field("stage")
		value(r.Stage)
	}
	if r.SSHHint != "" {
		field("ssh_hint")
		value(r.SSHHint)
	}
	write(close)
	return writeErr
}

func writeJSONResults(w io.Writer, results []runResult) error {
	if len(results) == 0 {
		_, err := io.WriteString(w, "[]\n")
		return err
	}
	_, err := io.WriteString(w, "[\n")
	for i := range results {
		if err == nil && i > 0 {
			_, err = io.WriteString(w, ",\n")
		}
		if err == nil {
			err = writeJSONResult(w, &results[i], true)
		}
		results[i].outData, results[i].errData = nil, nil
	}
	if err == nil {
		_, err = io.WriteString(w, "\n]\n")
	}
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
				case '\t':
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
