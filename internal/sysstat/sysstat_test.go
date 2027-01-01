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

func TestParseSampleFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
		want Sample
	}{
		{"empty", "", Sample{}},
		{"partial", "\nunknown 1\nup\ncpu\nMemTotal:\ndf\nMemAvailable: 3", Sample{MemAvail: 3}},
		{"invalid uptime", "up 7\nup\nup bad\nup 0\nup -1\nMemAvailable: 3", Sample{Uptime: 7 * time.Second, MemAvail: 3}},
		{"overflowing uptime", "up 7\nup 1e999", Sample{Uptime: 7 * time.Second}},
		{"non-numeric uptime", "up 7\nup NaN", Sample{Uptime: 7 * time.Second}},
		{"last uptime", "up 7\nup bad\nup 0.25", Sample{Uptime: 250 * time.Millisecond}},
		{"short cpu", "cpu 3 2 1 4", Sample{CPUBusy: 6, CPUTotal: 10}},
		{"guest ticks", "cpu 1 2 3 4 5 6 7 8 9 10", Sample{CPUBusy: 27, CPUTotal: 36}},
		{"invalid cpu", "cpu 3 2 1 4\ncpu 3 bad", Sample{}},
		{"invalid memory", "MemTotal: 10\nMemAvailable: 2\nMemTotal: bad\nMemAvailable:", Sample{}},
		{"short disk", "df 100 75 25 75% /\ndf 3 2 1 /", Sample{DiskUsed: 75, DiskAvail: 25}},
		{"invalid disk", "df fs 100 75 25 75% /\ndf fs 100 bad 12 - /", Sample{DiskAvail: 12}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Parse([]byte(tc.out)); got != tc.want {
				t.Fatalf("Parse(%q) = %+v, want %+v", tc.out, got, tc.want)
			}
		})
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

func TestLocal(t *testing.T) {
	a, err := Local()
	if err != nil {
		t.Fatal(err)
	}
	if a.CPUTotal == 0 || a.MemTotal == 0 || a.MemAvail == 0 || a.MemAvail > a.MemTotal || a.DiskUsed+a.DiskAvail == 0 {
		t.Fatalf("local sample: %+v", a)
	}
	b := nextCPUSample(t, a)
	if b.CPUTotal <= a.CPUTotal {
		t.Fatalf("cpu ticks: %d then %d", a.CPUTotal, b.CPUTotal)
	}
	if u := b.Usage(a); u.CPU < 0 || u.CPU > 100 || u.Mem < 0 || u.Mem > 100 {
		t.Fatalf("usage: %+v", u)
	}
}

func nextCPUSample(t *testing.T, prev Sample) Sample {
	t.Helper()
	// macOS can return the same host CPU counters across several samples.
	deadline := time.Now().Add(3 * time.Second)
	for {
		time.Sleep(100 * time.Millisecond)
		next, err := Local()
		if err != nil {
			t.Fatal(err)
		}
		if next.CPUTotal != prev.CPUTotal || time.Now().After(deadline) {
			return next
		}
	}
}
