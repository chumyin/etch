//go:build !windows

package etch

func (w *Window) contentCorners() func() float64 { return nil }

func knownFolder(PathName) string { return "" }
