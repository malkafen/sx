package sysstat

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS has no /proc: the CPU ticks come from the Mach host_statistics call
// (in libSystem, called like golang.org/x/sys/unix does, without cgo), the
// memory from sysctl.

//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics host_statistics "/usr/lib/libSystem.B.dylib"

var (
	libc_mach_host_self_trampoline_addr  uintptr
	libc_host_statistics_trampoline_addr uintptr
)

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err unix.Errno)

//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err unix.Errno)

const hostCPULoadInfo = 3 // HOST_CPU_LOAD_INFO

var hostPort = sync.OnceValue(func() uintptr {
	p, _, _ := syscall_syscall(libc_mach_host_self_trampoline_addr, 0, 0, 0)
	return p
})

// cpuMem reads the CPU ticks and the memory of this Mac.
func cpuMem() Sample {
	var s Sample
	// user, system, idle, nice (host_cpu_load_info)
	var ticks [4]uint32
	n := uint32(len(ticks))
	if kr, _, _ := syscall_syscall6(libc_host_statistics_trampoline_addr, hostPort(), hostCPULoadInfo,
		uintptr(unsafe.Pointer(&ticks)), uintptr(unsafe.Pointer(&n)), 0, 0); kr == 0 && n == uint32(len(ticks)) {
		s.CPUBusy = uint64(ticks[0]) + uint64(ticks[1]) + uint64(ticks[3])
		s.CPUTotal = s.CPUBusy + uint64(ticks[2])
	}
	s.MemTotal, s.MemAvail = mem()
	return s
}

// mem is the total and the available memory in kB; available is what
// Activity Monitor does not count as used: free pages and file cache
// (external, purgeable, speculative).
func mem() (total, avail uint64) {
	all, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0
	}
	page, err := unix.SysctlUint32("vm.pagesize")
	if err != nil {
		page = uint32(unix.Getpagesize())
	}
	var pages uint64
	for _, name := range []string{"vm.page_free_count", "vm.page_pageable_external_count",
		"vm.page_purgeable_count", "vm.page_speculative_count"} {
		if v, err := unix.SysctlUint32(name); err == nil {
			pages += uint64(v)
		}
	}
	return all / 1024, min(all, pages*uint64(page)) / 1024
}
