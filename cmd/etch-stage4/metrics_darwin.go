//go:build darwin && !ios

package main

import (
	"encoding/binary"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const rusageInfoV2 = 2

var (
	rusageOnce    sync.Once
	procPidRusage func(pid, flavor int32, buf unsafe.Pointer) int32
)

func initProcPidRusage() {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	purego.RegisterLibFunc(&procPidRusage, lib, "proc_pid_rusage")
}

// processFootprintBytes returns the process's macOS phys_footprint (ri_phys_footprint
// from RUSAGE_INFO_V2, byte offset 72), matching Activity Monitor and footprint(1)
// without requiring cgo.
func processFootprintBytes() uint64 {
	rusageOnce.Do(initProcPidRusage)
	if procPidRusage == nil {
		return 0
	}
	var info [512]byte
	if procPidRusage(int32(os.Getpid()), rusageInfoV2, unsafe.Pointer(&info[0])) != 0 {
		return 0
	}
	return binary.LittleEndian.Uint64(info[72:80])
}

// processCPUTime returns cumulative user + system CPU time consumed by this process.
func processCPUTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	u := time.Duration(ru.Utime.Sec)*time.Second + time.Duration(ru.Utime.Usec)*time.Microsecond
	s := time.Duration(ru.Stime.Sec)*time.Second + time.Duration(ru.Stime.Usec)*time.Microsecond
	return u + s
}
