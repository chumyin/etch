//go:build !js

package desktop

import (
	"os"
	"slices"

	"github.com/ekesti/etch/internal/host"
)

const loginArg = "--etch-opened-at-login"

var openedAtLogin = func() bool {
	var ok bool
	os.Args, ok = takeLoginArg(os.Args)
	return ok
}()

func takeLoginArg(args []string) ([]string, bool) {
	if i := slices.Index(args, loginArg); i > 0 {
		return slices.Delete(slices.Clone(args), i, i+1), true
	}
	return args, false
}

func appID() string {
	if info, ok := host.PackageInfo(); ok && info.Identifier != "" {
		return info.Identifier
	}
	return host.AppName()
}

// SetOpenAtLogin configures whether the app launches automatically at user login.
func SetOpenAtLogin(open bool) error {
	id, name := appID(), host.AppName()
	return host.OnMainValue(func() error { return host.Backend().App().SetOpenAtLogin(open, id, name, loginArg) })
}

// OpenAtLogin reports whether the app launches automatically at user login.
func OpenAtLogin() bool {
	id, name := appID(), host.AppName()
	return host.OnMainValue(func() bool { return host.Backend().App().OpenAtLogin(id, name, loginArg) })
}

// WasOpenedAtLogin reports whether the app was started automatically at user login.
func WasOpenedAtLogin() bool {
	return openedAtLogin || host.OnMainValue(func() bool { return host.Backend().App().OpenedAtLogin() })
}
