// Package sysstat reads what the tab bar shows of the host of the focused
// pane: its uptime and its CPU, memory and disk use.
package sysstat

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Sample is one reading of a host. CPU counters are cumulative, so the CPU
// use needs two samples; memory and disk are in kB. Zero means unknown.
type Sample struct {
	CPUBusy, CPUTotal   uint64
	MemTotal, MemAvail  uint64
	DiskUsed, DiskAvail uint64
	Uptime              time.Duration
}

// Usage is in percent; -1 is unknown.
type Usage struct{ CPU, Mem, Disk float64 }

// Usage of s; prev is the sample before it (for the CPU).
func (s Sample) Usage(prev Sample) Usage {
	u := Usage{CPU: -1, Mem: -1, Disk: -1}
	if prev.CPUTotal > 0 && s.CPUTotal > prev.CPUTotal && s.CPUBusy >= prev.CPUBusy {
		u.CPU = 100 * float64(s.CPUBusy-prev.CPUBusy) / float64(s.CPUTotal-prev.CPUTotal)
	}
	if s.MemTotal > 0 && s.MemAvail <= s.MemTotal {
		u.Mem = 100 * float64(s.MemTotal-s.MemAvail) / float64(s.MemTotal)
	}
	if t := s.DiskUsed + s.DiskAvail; t > 0 {
		u.Disk = 100 * float64(s.DiskUsed) / float64(t)
	}
	return u
}

// RemoteCommand prints what Parse reads. It runs under sh whatever the
// login shell is, and reads only /proc and df: nothing is installed.
const RemoteCommand = `exec sh -c 'printf "up "; cat /proc/uptime 2>/dev/null; ` +
	`echo; head -n 1 /proc/stat 2>/dev/null; ` +
	`grep -E "^(MemTotal|MemAvailable):" /proc/meminfo 2>/dev/null; ` +
	`printf "df "; df -Pk / 2>/dev/null | tail -n 1'`

// Parse reads the output of RemoteCommand.
func Parse(out []byte) Sample {
	var s Sample
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "up":
			s.parseUptime(f)
		case "cpu":
			s.CPUBusy, s.CPUTotal = cpu(f[1:])
		case "MemTotal:":
			s.MemTotal = num(f, 1)
		case "MemAvailable:":
			s.MemAvail = num(f, 1)
		case "df":
			// Filesystem 1024-blocks Used Available Capacity Mounted: the
			// file system name may hold spaces, so count from the end
			if n := len(f); n >= 6 {
				s.DiskUsed, s.DiskAvail = num(f, n-4), num(f, n-3)
			}
		}
	}
	return s
}

func (s *Sample) parseUptime(f []string) {
	if len(f) < 2 {
		return
	}
	if sec, err := strconv.ParseFloat(f[1], 64); err == nil && sec > 0 {
		s.Uptime = time.Duration(sec * float64(time.Second))
	}
}

// cpu sums the first line of /proc/stat: user nice system idle iowait irq
// softirq steal (guest time is already in user).
func cpu(f []string) (busy, total uint64) {
	var idle uint64
	for i := 0; i < len(f) && i < 8; i++ {
		v, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return 0, 0
		}
		total += v
		if i == 3 || i == 4 {
			idle += v
		}
	}
	return total - idle, total
}

func num(f []string, i int) uint64 {
	if i >= len(f) {
		return 0
	}
	v, _ := strconv.ParseUint(f[i], 10, 64)
	return v
}

// Local samples this machine: /proc where there is one, the disk of /.
func Local() (Sample, error) {
	s := cpuMem()
	if d, err := Uptime(); err == nil {
		s.Uptime = d
	}
	var fs unix.Statfs_t
	if err := unix.Statfs("/", &fs); err == nil {
		bs := uint64(fs.Bsize)
		s.DiskUsed = (fs.Blocks - fs.Bfree) * bs / 1024
		s.DiskAvail = fs.Bavail * bs / 1024
	}
	if s == (Sample{}) {
		return s, fmt.Errorf("no load figures on this system")
	}
	return s, nil
}

// FormatUptime is short: minutes under an hour, hours under a day, then days.
func FormatUptime(d time.Duration) string {
	switch {
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}
