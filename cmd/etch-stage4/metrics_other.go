//go:build !darwin || ios

package main

import (
	"runtime"
	"time"
)

func processFootprintBytes() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}

func processCPUTime() time.Duration {
	return 0
}
