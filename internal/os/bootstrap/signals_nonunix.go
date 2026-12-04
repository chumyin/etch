//go:build !unix

package bootstrap

// WatchSignals is a no-op on non-Unix platforms.
func WatchSignals(func()) {}
