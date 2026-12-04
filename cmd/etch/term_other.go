//go:build !darwin && !linux && !windows

package main

func enterRawMode(_ int) (func(), bool) {
	return func() {}, false
}

func termSize(_ int) (width, height int) {
	return 100, 30
}
