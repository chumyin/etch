//go:build !js

package desktop

import (
	"fmt"
	"strings"
	"sync"

	"github.com/ekesti/etch/internal/host"
)

var registeredSchemes struct {
	sync.Mutex
	set map[string]bool
}

func isURLScheme(s string) bool {
	for i, c := range []byte(s) {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (i == 0 || (c < '0' || c > '9') && c != '+' && c != '-' && c != '.') {
			return false
		}
	}
	return s != ""
}

func handlesRegisteredScheme(scheme string) bool {
	registeredSchemes.Lock()
	defer registeredSchemes.Unlock()
	return registeredSchemes.set[strings.ToLower(scheme)]
}

// RegisterURLScheme registers the app as the handler of URLs with scheme.
func RegisterURLScheme(scheme string) error {
	if !isURLScheme(scheme) {
		return fmt.Errorf("etch: invalid URL scheme %q", scheme)
	}
	scheme = strings.ToLower(scheme)
	registeredSchemes.Lock()
	if registeredSchemes.set == nil {
		registeredSchemes.set = map[string]bool{}
	}
	registeredSchemes.set[scheme] = true
	registeredSchemes.Unlock()
	id, name := appID(), host.AppName()
	return host.OnMainValue(func() error { return host.Backend().App().RegisterURLScheme(scheme, id, name) })
}

// UnregisterURLScheme unregisters scheme for this app (Linux, Windows).
func UnregisterURLScheme(scheme string) error {
	if !isURLScheme(scheme) {
		return fmt.Errorf("etch: invalid URL scheme %q", scheme)
	}
	scheme = strings.ToLower(scheme)
	registeredSchemes.Lock()
	delete(registeredSchemes.set, scheme)
	registeredSchemes.Unlock()
	id, name := appID(), host.AppName()
	return host.OnMainValue(func() error { return host.Backend().App().UnregisterURLScheme(scheme, id, name) })
}

// IsURLSchemeRegistered reports whether the system opens scheme URLs with this app.
func IsURLSchemeRegistered(scheme string) bool {
	if !isURLScheme(scheme) {
		return false
	}
	scheme = strings.ToLower(scheme)
	id, name := appID(), host.AppName()
	return host.OnMainValue(func() bool { return host.Backend().App().IsURLSchemeRegistered(scheme, id, name) })
}
