package client

import (
	"os"
	"strings"

	"ekesti.dev/etch/internal/os/bootstrap"
	"ekesti.dev/etch/internal/os/driver"
)

func init() {
	bootstrap.RegisterBackendOverride(func() driver.Backend {
		addr := strings.TrimSpace(os.Getenv("ETCH_DEV_HOST"))
		if addr == "" {
			return nil
		}
		return NewBackend(addr)
	})
}
