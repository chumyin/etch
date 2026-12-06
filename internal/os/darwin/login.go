//go:build darwin && !ios

package darwin

import (
	"fmt"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego/objc"

	"github.com/ekesti/etch/internal/os/driver"
)

// Starting at login uses SMAppService (macOS 13+, System Settings > General >
// Login Items), which requires running from a signed/bundled .app.

// SMAppService statuses.
const (
	smNotRegistered    = 0
	smEnabled          = 1
	smRequiresApproval = 2
)

// mainAppService returns the SMAppService of the app, or 0 before macOS 13.
func mainAppService() id {
	c := id(objc.GetClass("SMAppService"))
	if c == 0 {
		return 0
	}
	return send(c, "mainAppService")
}

func bundlePath() (string, error) {
	path := goString(send(send(class("NSBundle"), "mainBundle"), "bundlePath"))
	if !strings.HasSuffix(path, ".app") {
		return "", fmt.Errorf("etch: starting at login requires running inside a macOS .app bundle: %w", driver.ErrUnsupported)
	}
	return path, nil
}

func (a appController) SetOpenAtLogin(open bool, appID, name, arg string) error {
	var err error
	withPool(func() {
		if _, err = bundlePath(); err != nil {
			return
		}
		svc := mainAppService()
		if svc == 0 {
			err = driver.ErrUnsupported
			return
		}
		if !open && sendInt(svc, "status") == smNotRegistered {
			return
		}
		selector := "unregisterAndReturnError:"
		if open {
			selector = "registerAndReturnError:"
		}
		var nserr id
		if !sendBool(svc, selector, uintptr(unsafe.Pointer(&nserr))) {
			err = fmt.Errorf("etch: %s", goString(send(nserr, "localizedDescription")))
			return
		}
		if open && sendInt(svc, "status") == smRequiresApproval {
			err = fmt.Errorf("etch: allow %s to open at login in System Settings > General > Login Items", name)
		}
	})
	return err
}

func (a appController) OpenAtLogin(appID, name, arg string) bool {
	ok := false
	withPool(func() {
		if _, err := bundlePath(); err != nil {
			return
		}
		if svc := mainAppService(); svc != 0 {
			ok = sendInt(svc, "status") == smEnabled
		}
	})
	return ok
}

// OpenedAtLogin reports whether the launch Apple Event said the app was
// started as a login item, recorded in applicationDidFinishLaunching:.
func (a appController) OpenedAtLogin() bool { return a.b.openedAtLogin }

// launchedAsLoginItem reports whether the Apple Event being handled, the
// one that launched the app, marks it as started at login.
func launchedAsLoginItem() bool {
	const keyAEPropData, keyAELaunchedAsLogInItem = 'p'<<24 | 'r'<<16 | 'd'<<8 | 't', 'l'<<24 | 'g'<<16 | 'i'<<8 | 't'
	ev := send(send(class("NSAppleEventManager"), "sharedAppleEventManager"), "currentAppleEvent")
	if ev == 0 {
		return false
	}
	prop := send(ev, "paramDescriptorForKeyword:", keyAEPropData)
	return prop != 0 && uint32(send(prop, "enumCodeValue")) == keyAELaunchedAsLogInItem
}
