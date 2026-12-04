package bootstrap

import (
	"sync"

	"github.com/ekesti/etch/internal/os/driver"
)

var (
	overrideMu sync.RWMutex
	overrideFn func() driver.Backend
)

// RegisterBackendOverride installs an optional startup factory checked before
// constructing the native OS backend. Returning nil falls back to the native
// backend for the current OS. Passing nil clears any registered override.
func RegisterBackendOverride(fn func() driver.Backend) {
	overrideMu.Lock()
	overrideFn = fn
	overrideMu.Unlock()
}

func resolveBackendOverride() driver.Backend {
	overrideMu.RLock()
	fn := overrideFn
	overrideMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}
