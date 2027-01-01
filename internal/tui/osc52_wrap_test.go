package tui

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestOSC52LinePause(t *testing.T) {
	line := strings.Repeat("A", 76) + "\r\n"
	for _, count := range []int{2, 46} {
		for _, end := range []string{"", "ZGVm\x1b\\"} {
			for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
				t.Run(fmt.Sprintf("%d/closed=%t/%x", count, end != "", paste[0]), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						events := timedEventsWithCapacity(t, func(send func(string)) {
							send("\x1b]52;c;")
							time.Sleep(80 * time.Millisecond)
							send(strings.Repeat(line, count))
							time.Sleep(80 * time.Millisecond)
							send(strings.Repeat(line, 64-count) + end + paste)
						}, 64*len(line)+16)
						if got := pastePaneInput(t, events); got != controlPaste {
							t.Fatalf("pane received %d bytes, want %q", len(got), controlPaste)
						}
					})
				})
			}
		}
	}
}

func TestOSC52SplitWrap(t *testing.T) {
	const header = "\x1b]52;c;"
	for _, cut := range []int{3, 4, len(header)} {
		for _, split := range []bool{false, true} {
			for _, tc := range []struct{ tail, want string }{{"ZGVm\x1b\\", ""}, {"\r", "\r"}} {
				t.Run(fmt.Sprintf("cut=%d/split=%t/tail=%x", cut, split, tc.tail), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						got := deliveredBeforeEOF(t, func(send func(string)) {
							send(header[:cut])
							time.Sleep(80 * time.Millisecond)
							line := header[cut:] + "YWJj\r"
							if split {
								send(line)
								send("\n")
							} else {
								send(line + "\n")
							}
							time.Sleep(80 * time.Millisecond)
							send(tc.tail)
							send(controlPaste)
						})
						if got != tc.want+controlPaste {
							t.Fatalf("pane received %q", got)
						}
					})
				})
			}
		}
	}
}

func TestOSC52FirstRead(t *testing.T) {
	const line = "\x1b]52;c;YWJj\r\n"
	for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
		for cut := 3; cut <= len(line); cut++ {
			t.Run(fmt.Sprintf("%d/%x", cut, paste[0]), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					got := deliveredBeforeEOF(t, func(send func(string)) {
						send(line[:cut])
						if cut != len(line) {
							send(line[cut:])
						}
						time.Sleep(80 * time.Millisecond)
						send("ZGVm\x1b\\")
						send(paste)
					})
					if got != controlPaste {
						t.Fatalf("got %q", got)
					}
				})
			})
		}
	}
}

func TestOSC52FirstReadLimit(t *testing.T) {
	for _, gap := range []time.Duration{49 * time.Millisecond, 50 * time.Millisecond, 80 * time.Millisecond} {
		for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
			t.Run(fmt.Sprintf("%v/%x", gap, paste[0]), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					got := deliveredBeforeEOF(t, func(send func(string)) {
						send("\x1b]52;c;YWJj\r")
						time.Sleep(gap)
						send("\nab")
						send(paste)
					})
					want := controlPaste
					if gap >= 50*time.Millisecond {
						want = "\nab" + want
					}
					if got != want {
						t.Fatalf("pane received %q, want %q", got, want)
					}
				})
			})
		}
	}
}
