package tui

import (
	"fmt"
	"strings"
	"testing"
)

func benchmarkScreen(b *testing.B, cols, rows int) *screen {
	b.Helper()
	s := newScreen(cols, rows)
	b.Cleanup(s.close)
	line := "\x1b[1;32mready\x1b[m \x1b[34m" + strings.Repeat("x", cols-7) + "\x1b[m\r\n"
	writeScreen(b, s, strings.Repeat(line, histMax+rows-1))
	if len(s.hist) != histMax {
		b.Fatalf("history length = %d, want %d", len(s.hist), histMax)
	}
	return s
}

func BenchmarkScreenWrite(b *testing.B) {
	for _, tc := range []struct{ name, line string }{
		{"plain", "building package 123 of 456: processing input files\r\n"},
		{"colour", strings.Repeat("\x1b[32mok\x1b[m \x1b[1;34mfile\x1b[m ", 8) + "\r\n"},
		{"wrapped", strings.Repeat("0123456789abcdef", 32) + "\r\n"},
		{"UTF-8", "café 世界 日本語 résumé 🌍\r\n"},
	} {
		data := []byte(strings.Repeat(tc.line, 4096/len(tc.line)))
		for _, shared := range []bool{false, true} {
			b.Run(fmt.Sprintf("%s/shared=%t", tc.name, shared), func(b *testing.B) {
				s := benchmarkScreen(b, 80, 24)
				if shared {
					src := s.share(false)
					b.Cleanup(src.release)
				}
				b.SetBytes(int64(len(data)))
				b.ReportAllocs()
				for b.Loop() {
					_, _ = s.Write(data)
				}
			})
		}
	}
}

func BenchmarkScreenLines(b *testing.B) {
	for _, size := range [][2]int{{80, 24}, {240, 60}} {
		cols, rows := size[0], size[1]
		for _, mode := range []string{"live", "history", "selection"} {
			b.Run(fmt.Sprintf("%dx%d/%s", cols, rows, mode), func(b *testing.B) {
				s := benchmarkScreen(b, cols, rows)
				writeScreen(b, s, "\x1b[32mready\x1b[m $ ")
				switch mode {
				case "history":
					s.setScroll(true)
					s.scrollBy(histMax / 2)
				case "selection":
					s.selStart(0, cols/2)
					s.selTo(rows-1, cols/2)
				}
				b.ReportAllocs()
				for b.Loop() {
					s.lines(true)
				}
			})
		}
	}
}
