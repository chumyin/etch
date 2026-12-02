//go:build !darwin || ios

package main

import "runtime"

func processFootprintBytes() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}
