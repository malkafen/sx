package main

import (
	"strings"
	"testing"
)

func TestRetainedCells(t *testing.T) {
	for _, status := range []string{"layout saved", "restored 2 tabs · 3 of 3 panes connected"} {
		t.Run(status, func(t *testing.T) {
			last := len([]rune(status)) - 1
			wire := strings.Repeat(" ", last) + "d\r" + strings.TrimSuffix(status, "d")
			got, err := render(strings.NewReader(wire))
			if err != nil || strings.TrimRight(got, "\n") != status {
				t.Fatalf("screen %q, error %v", got, err)
			}
			got, err = render(strings.NewReader(wire + "!"))
			if err != nil || strings.Contains(got, status) {
				t.Fatalf("overwritten cell: %q, error %v", got, err)
			}
		})
	}
}
