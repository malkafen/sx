//go:build !darwin

package sysstat

import (
	"bytes"
	"os"
)

// cpuMem reads the CPU and memory figures from /proc.
func cpuMem() Sample {
	var b bytes.Buffer
	if st, err := os.ReadFile("/proc/stat"); err == nil {
		line, _, _ := bytes.Cut(st, []byte("\n"))
		b.Write(line)
		b.WriteByte('\n')
	}
	if mi, err := os.ReadFile("/proc/meminfo"); err == nil {
		b.Write(mi)
	}
	return Parse(b.Bytes())
}
