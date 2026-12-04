//go:build !windows || (!amd64 && !arm64)

package bootstrap

// KnownFolder returns "" on non-Windows platforms.
func KnownFolder(string) string { return "" }
