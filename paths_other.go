//go:build !windows

package etch

// knownFolder is "" where the system keeps no known folders.
func knownFolder(PathName) string { return "" }
