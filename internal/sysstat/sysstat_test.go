package sysstat

import (
	"testing"
	"time"
)

func TestParseAndUsage(t *testing.T) {
	a := Parse([]byte("up 90061.52 170000.10\ncpu  100 0 100 700 100 0 0 0 0 0\n" +
		"MemTotal:       8000 kB\nMemAvailable:   2000 kB\n" +
		"df /dev/my disk 1000 750 250 75% /\n"))
	if a.MemTotal != 8000 || a.MemAvail != 2000 || a.DiskUsed != 750 || a.DiskAvail != 250 ||
		a.Uptime != 90061520*time.Millisecond {
		t.Fatalf("parse: %+v", a)
	}
	if u := a.Usage(Sample{}); u.CPU != -1 || u.Mem != 75 || u.Disk != 75 {
		t.Fatalf("first usage: %+v", u)
	}
	// 100 more jiffies, 50 of them idle or iowait
	b := Parse([]byte("cpu  130 0 120 740 110 0 0 0 0 0\n"))
	if u := b.Usage(a); u.CPU != 50 || u.Mem != -1 || u.Disk != -1 {
		t.Fatalf("second usage: %+v", u)
	}
}

func TestFormatUptime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		42 * time.Minute:              "42m",
		5*time.Hour + time.Minute:     "5h",
		23*time.Hour + 59*time.Minute: "23h",
		24 * time.Hour:                "1d",
		100*24*time.Hour + time.Hour:  "100d",
	} {
		if got := FormatUptime(d); got != want {
			t.Errorf("FormatUptime(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestLocal: this machine gives all figures (macOS without /proc too), and
// the CPU counters go on.
func TestLocal(t *testing.T) {
	a, err := Local()
	if err != nil {
		t.Fatal(err)
	}
	if a.CPUTotal == 0 || a.MemTotal == 0 || a.MemAvail == 0 || a.MemAvail > a.MemTotal || a.DiskUsed+a.DiskAvail == 0 {
		t.Fatalf("local sample: %+v", a)
	}
	time.Sleep(100 * time.Millisecond)
	b, _ := Local()
	if b.CPUTotal <= a.CPUTotal {
		t.Fatalf("cpu ticks: %d then %d", a.CPUTotal, b.CPUTotal)
	}
	if u := b.Usage(a); u.CPU < 0 || u.CPU > 100 || u.Mem < 0 || u.Mem > 100 {
		t.Fatalf("usage: %+v", u)
	}
}
