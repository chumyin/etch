//go:build !windows

package etch

func (w *Window) contentCorners() float64 { return 0 }

func knownFolder(PathName) string { return "" }
