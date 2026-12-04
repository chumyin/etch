// Package etch is a desktop UI framework written in pure Go without cgo.
//
// Core package etch covers App, Window/Flyout, Screen, Content, and the main
// event loop. Unified cross-platform desktop capabilities live in
// github.com/ekesti/etch/sys/* (theme, menu, dialog, clipboard, locale, paths,
// shell, input, transfer) and OS-specific escape hatches live in
// github.com/ekesti/etch/native/{macos,windows,linux}.
//
// # Threading
//
// The system's UI toolkits (AppKit, GTK, Win32) must be driven from the
// process' main thread. Etch locks the main goroutine to the main thread during
// package initialization, so App.Run must be called from main(). Every other
// function and method is safe to call from any goroutine: calls made off the
// main thread are forwarded to it and wait for the result.
package etch

import (
	"runtime"
	"sync"
	"time"

	"github.com/ekesti/etch/internal/os/bootstrap"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
)

// Version is the Etch framework version.
const Version = "0.10.0"

func init() {
	// Cocoa, GTK and Win32 all require the UI to live on the thread that
	// started the process. Keep the main goroutine there.
	runtime.LockOSThread()

	host.Backend = backend
	host.IsMainThread = isMainThread
	host.OnMain = onMain
	host.PostMain = postMain
	host.NeedsApp = needsApp
	host.WaitReady = App.waitReady
	host.WhenReady = App.WhenReady
	host.IsReady = App.IsReady
	host.Stopped = loop.stopped
	host.Initialized = func() bool { return App.initialized.Load() }
	host.OnQuit = App.OnQuit
	host.AppName = App.Name
	host.PackageInfo = packageInfo
	host.SetPackageMeta = func(name, version, id, schemes, exts string) {
		pkgMetaOverride.Store(&packageMeta{
			name:           name,
			version:        version,
			identifier:     id,
			urlSchemes:     schemes,
			fileExtensions: exts,
		})
	}
	host.FireOpenFile = func(p string) { fire1(&App.onOpenFile, p) }
	host.FireNotificationClick = func(id string) { fire1(&App.onNotificationClick, id) }
	host.DeliverArgs = deliverArgs
	host.URLArgs = urlArgs
	host.HandleScheme = handlesScheme
	host.MakeTrayAnchor = func(native func() (driver.Tray, bool)) any {
		return &TrayAnchor{get: native}
	}
	host.SetWindowThumbBar = setWindowThumbBar
	host.WindowThumbButtons = windowThumbButtons
	host.WindowNative = func(win any) driver.Window {
		if w, ok := win.(*Window); ok && w != nil {
			return w.native
		}
		return nil
	}
	host.NativeOrNilWindow = func(win any) driver.Window {
		if w, ok := win.(*Window); ok && w != nil {
			return w.native
		}
		return nil
	}
	host.CloseWindow = func(win any) {
		if w, ok := win.(*Window); ok && w != nil {
			w.close()
		}
	}
	host.ContentCommand = func(win any, cmd string) {
		if w, ok := win.(*Window); ok && w != nil {
			w.contentCommand(cmd)
		}
	}
	host.FocusedWindow = func() any {
		w := FocusedWindow()
		if w == nil {
			return nil
		}
		return w
	}
	host.Windows = func() []host.WindowHandle {
		var out []host.WindowHandle
		withWindowsSnapshot(func(list []*Window) {
			out = make([]host.WindowHandle, 0, len(list))
			for _, w := range list {
				out = append(out, host.WindowHandle{Win: w, Native: w.native})
			}
		})
		return out
	}
	host.WindowSetVibrancy = func(win any, material string) {
		if w, ok := win.(*Window); ok && w != nil {
			w.SetVibrancy(material)
		}
	}
	host.WindowSetVibrancyTint = func(win any, color string) error {
		if w, ok := win.(*Window); ok && w != nil {
			return w.SetVibrancyTint(color)
		}
		return errDestroyed
	}
	host.UpdateBackgrounds = updateBackgrounds
	host.ContentThemeChanged = contentThemeChanged
	host.ContentLocaleChanged = contentLocaleChanged
	host.SetPendingGTKCSS = func(fn func()) { pendingGTKCSS = fn }
	host.RunPendingGTKCSS = func() {
		if load := pendingGTKCSS; load != nil {
			pendingGTKCSS = nil
			load()
		}
	}
	host.ActivationPolicy = activationPolicyString
	host.SetActivationPolicy = setActivationPolicyString
	host.SetTestBackend = func(b driver.Backend) {
		backendOnce.Do(func() { theBackend = b })
	}
	host.SetStopGrace = func(d time.Duration) { stopGrace = d }
	host.FireQuitHook = func() { fire(&App.onQuit) }
	host.DrainMainLoop = loop.drain
}

var (
	backendOnce    sync.Once
	theBackend     driver.Backend
	pendingGTKCSS  func()
	policyMu       sync.Mutex
	appPolicy      = "regular"
)

func activationPolicyString() string {
	policyMu.Lock()
	defer policyMu.Unlock()
	if appPolicy == "" {
		return "regular"
	}
	return appPolicy
}

func setActivationPolicyString(p string) {
	if p == "" {
		p = "regular"
	}
	policyMu.Lock()
	appPolicy = p
	policyMu.Unlock()
	if App.initialized.Load() {
		onMain(func() { backend().App().SetActivationPolicy(p) })
	}
}

// backend returns the platform backend, creating it on first use.
func backend() driver.Backend {
	backendOnce.Do(func() { theBackend = bootstrap.NewBackend() })
	return theBackend
}
