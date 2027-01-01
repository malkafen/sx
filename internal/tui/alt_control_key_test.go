package tui

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestReplyKeyOnRealClock(t *testing.T) {
	for _, key := range []string{"\x7f", "\x08", "\r", "\t", "\x1b[3~"} {
		t.Run(fmt.Sprintf("%x", key), func(t *testing.T) {
			t.Parallel()
			want := timedPaneInput(t, func(send func(string)) { send(key + controlPaste) })
			got := timedPaneInput(t, func(send func(string)) {
				send("\x1b]1")
				time.Sleep(1020 * time.Millisecond)
				send(key + controlPaste)
			})
			if got != "\x1b]1"+want {
				t.Errorf("Alt and key %q produced %q, want %q", key, got, "\x1b]1"+want)
			}
			got = timedPaneInput(t, func(send func(string)) {
				sendLateColor(send)
				send(key)
				send("ab")
				send(controlPaste)
			})
			want = timedPaneInput(t, func(send func(string)) { send(key + "ab" + controlPaste) })
			if got != want {
				t.Errorf("late reply and key %q produced %q, want %q", key, got, want)
			}
		})
	}
}

func sendLateColor(send func(string)) {
	send("\x1b]11;rgb:")
	time.Sleep(500 * time.Millisecond)
	send("11/")
	time.Sleep(650 * time.Millisecond)
}

func TestReplyKeyMatrix(t *testing.T) {
	keys := []string{"\x7f", "\x1b[3~", "\x9b3~", "\x1b[3;5~", "\x1b[127u"}
	for b := byte(0); b < ansi.SP; b++ {
		switch b {
		case ansi.ESC, ansi.BEL, ansi.CAN, ansi.SUB:
			continue
		}
		keys = append(keys, string(b))
	}
	for _, key := range keys {
		t.Run(fmt.Sprintf("%x", key), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkReplyKey(t, key)
			})
		})
	}
}

func checkReplyKey(t *testing.T, key string) {
	t.Helper()
	want := deliveredBeforeEOF(t, func(send func(string)) { send(key + "ab" + controlPaste) })
	for _, prefix := range []string{"\x1b]1", "\x1bP1x", "\x1b_G"} {
		for _, gap := range []time.Duration{80 * time.Millisecond, 1020 * time.Millisecond} {
			got := deliveredBeforeEOF(t, func(send func(string)) {
				send(prefix)
				time.Sleep(gap)
				send(key + "ab" + controlPaste)
			})
			if got != prefix+want {
				t.Errorf("after %q and %v got %q, want %q", prefix, gap, got, prefix+want)
			}
		}
	}
	for _, prefix := range []string{"\x1b]11;rgb:", "\x1bP>|version", "\x1b_Gi=3;"} {
		for _, tail := range []string{"", "22/"} {
			checkControlDuringReply(t, prefix, tail+key, want)
		}
	}
}

func checkControlDuringReply(t *testing.T, prefix, input, want string) {
	t.Helper()
	for _, late := range []bool{false, true} {
		got := deliveredBeforeEOF(t, func(send func(string)) {
			send(prefix)
			if late {
				time.Sleep(500 * time.Millisecond)
				send("11/")
				time.Sleep(650 * time.Millisecond)
			} else {
				time.Sleep(80 * time.Millisecond)
			}
			send(input)
			send("ab")
			send(controlPaste)
		})
		if got != want {
			t.Errorf("after %q and %q (late %v) got %q, want %q", prefix, input, late, got, want)
		}
	}
}

func TestLateReplyTerminators(t *testing.T) {
	for _, end := range []string{"\x07", "\x18", "\x1a", "\x9c", "\x1b\\"} {
		synctest.Test(t, func(t *testing.T) {
			got := deliveredBeforeEOF(t, func(send func(string)) {
				sendLateColor(send)
				send("22/33" + end + "ab" + controlPaste)
			})
			if got != "ab"+controlPaste {
				t.Fatalf("terminator %q produced %q", end, got)
			}
		})
	}
}

func TestLateReplyCannotHoldInputForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := deliveredBeforeEOF(t, func(send func(string)) {
			sendLateColor(send)
			send("22/")
			time.Sleep(600 * time.Millisecond)
			send("33")
			time.Sleep(600 * time.Millisecond)
			send("next")
		})
		if got != "next" {
			t.Fatalf("ongoing reads kept the reply alive: %q", got)
		}
	})
}

func deliveredBeforeEOF(t *testing.T, run func(func(string))) string {
	t.Helper()
	send, events, finish := controlStream(t)
	run(send)
	time.Sleep(200 * time.Millisecond)
	synctest.Wait()
	n := len(events)
	finish()
	if len(events) != n {
		t.Error("closing the stream released pending input")
	}
	return pastePaneInput(t, events)
}

func TestControlBytesInCompleteReply(t *testing.T) {
	for _, prefix := range []string{"\x1b]999;", "\x1bP>|version", "\x1b_Gi=3;"} {
		for _, key := range []string{"\t", "\r", "\x7f"} {
			synctest.Test(t, func(t *testing.T) {
				got := deliveredBeforeEOF(t, func(send func(string)) {
					send(prefix)
					time.Sleep(80 * time.Millisecond)
					send("22/" + key + "suffix\x1b\\" + controlPaste)
				})
				if got != controlPaste {
					t.Fatalf("after %q with %q got %q", prefix, key, got)
				}
			})
		}
	}
}

func TestLateReplyDuringBurst(t *testing.T) {
	for _, prefix := range []string{"\x1b]11;rgb:", "\x1bP>|version", "\x1b_Gi=3;"} {
		for _, tc := range []struct {
			name       string
			reads      int
			gap        time.Duration
			tail, want string
		}{
			{"paste", 24, 90 * time.Millisecond, controlPaste, controlPaste},
			{"key", 24, 90 * time.Millisecond, "f\rnext", "\rnext"},
			{"closed", 24, 150 * time.Millisecond, "f\tx\x1b\\next", "next"},
			{"idle", 24, 300 * time.Millisecond, "next", "next"},
			{"limit", 33, 90 * time.Millisecond, "x", "x"},
		} {
			t.Run(prefix+"/"+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					got := deliveredBeforeEOF(t, func(send func(string)) {
						send(prefix)
						for range tc.reads {
							time.Sleep(90 * time.Millisecond)
							send("f")
						}
						time.Sleep(tc.gap)
						send(tc.tail)
					})
					if got != tc.want {
						t.Fatalf("pane received %q, want %q", got, tc.want)
					}
				})
			})
		}
	}
}

func TestSplitControlBytesInReply(t *testing.T) {
	const suffix = "suffix\x1b\\"
	for _, prefix := range []string{"\x1b]999;", "\x1bP>|version", "\x1b_Gi=3;"} {
		for _, key := range []string{"\t", "\r", "\x7f"} {
			t.Run(fmt.Sprintf("%s/%x", prefix, key), func(t *testing.T) {
				for cut := range len(suffix) {
					synctest.Test(t, func(t *testing.T) {
						got := deliveredBeforeEOF(t, func(send func(string)) {
							send(prefix)
							time.Sleep(80 * time.Millisecond)
							send("22/" + key + suffix[:cut])
							send(suffix[cut:] + controlPaste)
						})
						if got != controlPaste {
							t.Fatalf("split %d produced %q", cut, got)
						}
					})
				}
			})
		}
	}
}

func TestReplyAcrossSeveralReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := deliveredBeforeEOF(t, func(send func(string)) {
			send("\x1b]999;")
			time.Sleep(80 * time.Millisecond)
			send("22/\r\n")
			send("\u041c")
			send("suffix")
			send("\x1b")
			send("\\" + controlPaste)
		})
		if got != controlPaste {
			t.Fatalf("terminal reply became input %q", got)
		}
	})
}

func TestReplyKeyWithoutTerminator(t *testing.T) {
	for _, input := range []string{"\r", "\rx", "\r\u041c", "\t", "\x7f"} {
		for _, gap := range []time.Duration{
			0, 49 * time.Millisecond, 50 * time.Millisecond, 51 * time.Millisecond,
			100 * time.Millisecond, 150 * time.Millisecond,
		} {
			synctest.Test(t, func(t *testing.T) {
				got := deliveredBeforeEOF(t, func(send func(string)) {
					sendLateColor(send)
					send("22/" + input)
					if gap > 0 {
						time.Sleep(gap)
						send("a")
					}
				})
				want := input
				if gap > 0 {
					want += "a"
				}
				if got != want {
					t.Fatalf("gap %v produced %q, want %q", gap, got, want)
				}
			})
		}
	}
}

func TestReplyKeyBeforeDeadline(t *testing.T) {
	for _, prefix := range []string{"\x1b]11;rgb:", "\x1bP>|version", "\x1b_Gi=3;"} {
		for _, gap := range []time.Duration{
			time.Second, 1020 * time.Millisecond, 1049 * time.Millisecond,
			1050 * time.Millisecond, 1099 * time.Millisecond,
		} {
			t.Run(prefix+"/"+gap.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					got := deliveredBeforeEOF(t, func(send func(string)) {
						send(prefix)
						time.Sleep(gap)
						send("22/\r")
						send("ab")
						send(controlPaste)
					})
					if got != "\rab"+controlPaste {
						t.Fatalf("got %q", got)
					}
				})
			})
		}
	}
}

func TestSplitOSCBeforePaste(t *testing.T) {
	for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
		testAltReads(t, 80*time.Millisecond, controlPaste, "\x1b]999;", "22/\r", "suffix", "\x1b\\", paste)
		testAltReads(t, 80*time.Millisecond, controlPaste, "\x1b]52;c;", "YWJj\r", "\n", "ZGVm", "\x1b\\", paste)
		testAltReads(t, 80*time.Millisecond, "\rab"+controlPaste, "\x1b]11", ";rgb:11/22/33\r", "ab", paste)
	}
}

func TestSplitOSCHeaderBeforeKey(t *testing.T) {
	const header = "\x1b]11;"
	for cut := 3; cut <= len(header); cut++ {
		for _, gap := range []time.Duration{20 * time.Millisecond, 80 * time.Millisecond, 150 * time.Millisecond, 1020 * time.Millisecond} {
			for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
				t.Run(fmt.Sprintf("%d/%v/%x", cut, gap, paste[0]), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						got := deliveredBeforeEOF(t, func(send func(string)) {
							send(header[:cut])
							time.Sleep(gap)
							send(header[cut:] + "rgb:11/22/33\r")
							if gap == 20*time.Millisecond {
								time.Sleep(80 * time.Millisecond)
							}
							send("ab")
							send(paste)
						})
						if got != "\rab"+controlPaste {
							t.Errorf("split %d, gap %v, paste %q: got %q", cut, gap, paste, got)
						}
					})
				})
			}
		}
	}
}

func TestLongOSC52Reply(t *testing.T) {
	line := strings.Repeat("A", 76) + "\r\n"
	for _, tc := range []struct {
		name       string
		gap        time.Duration
		tail, want string
	}{
		{"closed", 0, "ZGVm\x1b\\", ""},
		{"delayed", 80 * time.Millisecond, "ZGVm\x1b\\", ""},
		{"key", 80 * time.Millisecond, "\r", "\r"},
	} {
		for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
			t.Run(fmt.Sprintf("%s/%x", tc.name, paste[0]), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					events := timedEventsWithCapacity(t, func(send func(string)) {
						send("\x1b]52;c;")
						time.Sleep(80 * time.Millisecond)
						for range 64 {
							send(line)
						}
						time.Sleep(tc.gap)
						if strings.HasSuffix(tc.tail, "\x1b\\") {
							send(tc.tail[:len(tc.tail)-1])
							send("\\")
						} else {
							send(tc.tail)
						}
						send(paste)
					}, 64*len(line)+16)
					if got, want := pastePaneInput(t, events), tc.want+controlPaste; got != want {
						t.Fatalf("pane received %d bytes, want %q", len(got), want)
					}
				})
			})
		}
	}
}
