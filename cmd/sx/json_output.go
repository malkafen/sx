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

type jsonResultWriter struct {
	dst io.Writer
	err error
}

func (w *jsonResultWriter) write(s string) {
	if w.err != nil {
		return
	}
	n, err := io.WriteString(w.dst, s)
	if err == nil && n != len(s) {
		err = io.ErrShortWrite
	}
	w.err = err
}

func (w *jsonResultWriter) value(v any) {
	if w.err != nil {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		w.err = err
		return
	}
	w.write(string(b))
}

func (w *jsonResultWriter) stream(chunks *outputChunks, fallback string) {
	if w.err == nil {
		w.err = writeJSONString(w.dst, chunks, fallback)
	}
}

func writeJSONResult(w io.Writer, r *runResult, pretty bool) error {
	open, sep, colon, close := "{", ",", ":", "}"
	if pretty {
		open, sep, colon, close = "  {\n    ", ",\n    ", ": ", "\n  }"
	}
	out := jsonResultWriter{dst: w}
	field := func(name string) { out.write(sep + `"` + name + `"` + colon) }
	if len(r.hosts) > 0 {
		out.write(open + `"count"` + colon)
		out.value(len(r.hosts))
		field("hosts")
		out.value(r.hosts)
	} else {
		out.write(open + `"host"` + colon)
		out.value(r.Host)
	}
	field("exit")
	out.value(r.Exit)
	field("stdout")
	out.stream(r.outData, r.Stdout)
	field("stderr")
	out.stream(r.errData, r.Stderr)
	if len(r.hosts) == 0 {
		field("duration_ms")
		out.value(r.DurationMs)
	}
	if r.TimedOut {
		field("timed_out")
		out.write("true")
	}
	if r.Truncated {
		field("truncated")
		out.write("true")
	}
	optionalString := func(name, value string) {
		if value != "" {
			field(name)
			out.value(value)
		}
	}
	optionalString("error", r.Error)
	optionalString("error_kind", r.ErrorKind)
	optionalString("stage", r.Stage)
	optionalString("ssh_hint", r.SSHHint)
	out.write(close)
	return out.err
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
	out := jsonStringWriter{dst: w, buf: make([]byte, 0, outputChunkSize)}
	if c == nil {
		if err := out.writePart([]byte(fallback)); err != nil {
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
			if err := out.writePart(p[:end]); err != nil {
				return err
			}
			held = append(held, p[end:]...)
		}
		if err := out.writePart(held); err != nil {
			return err
		}
	}
	if err := writeJSONBuffer(w, out.buf); err != nil {
		return err
	}
	_, err := io.WriteString(w, `"`)
	return err
}

type jsonStringWriter struct {
	dst io.Writer
	buf []byte
}

func writeJSONBuffer(w io.Writer, buf []byte) error {
	if len(buf) == 0 {
		return nil
	}
	n, err := w.Write(buf)
	if err == nil && n != len(buf) {
		err = io.ErrShortWrite
	}
	return err
}

func (s *jsonStringWriter) writePart(p []byte) error {
	buf := s.buf
	for i := 0; i < len(p); {
		if cap(buf)-len(buf) < 6 {
			if err := writeJSONBuffer(s.dst, buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
		c := p[i]
		if c < utf8.RuneSelf {
			buf = appendJSONASCII(buf, c)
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
	s.buf = buf
	return nil
}

var jsonShortEscape = [utf8.RuneSelf]byte{
	'\\': '\\', '"': '"', '\n': 'n', '\r': 'r', '\t': 't', '\b': 'b', '\f': 'f',
}

func appendJSONASCII(buf []byte, c byte) []byte {
	const hex = "0123456789abcdef"
	if escape := jsonShortEscape[c]; escape != 0 {
		return append(buf, '\\', escape)
	}
	if c < 0x20 || c == '<' || c == '>' || c == '&' {
		return append(buf, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
	}
	return append(buf, c)
}
