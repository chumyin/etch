//go:build (!darwin && !linux && !windows) || ios

package watch

func backendSupported() bool      { return false }
func backendNativeCoalesce() bool { return false }

func startBackend(*Watcher, config) (backend, error) {
	return nil, ErrUnsupported
}
