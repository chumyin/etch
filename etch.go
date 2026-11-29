// Package etch is a desktop UI framework written in pure Go without cgo.
//
// Core package etch covers App, Window/Flyout, Content, Menu, Dialog, Drag,
// Clipboard, Screen, Theme, Locale, Paths, and Vibrancy. Additional desktop
// integrations (Tray, GlobalShortcut, Notification, Shell, Secrets, Power,
// Network, DeepLink, Login, RecentDocs, JumpList, ThumbBar, SingleInstance) live
// in github.com/ekesti/etch/desktop.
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

	"github.com/ekesti/etch/internal/host"
	"github.com/ekesti/etch/internal/platform"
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
	host.Initialized = func() bool { return App.initialized }
	host.OnQuit = App.OnQuit
	host.Quit = App.Quit
	host.AppName = App.Name
	host.AppVersion = App.Version
	host.AppPath = func(name string) (string, error) { return App.Path(PathName(name)) }
	host.SetAppPath = func(name, dir string) { App.SetPath(PathName(name), dir) }
	host.PackageInfo = packageInfo
	host.SetPackageMeta = func(name, version, id, schemes, exts string) {
		packageName, packageVersion, packageIdentifier = name, version, id
		packageURLSchemes, packageFileExtensions = schemes, exts
	}
	host.IsPackaged = App.IsPackaged
	host.IsDev = IsDev
	host.MenuSnapshot = func(mAny any) *platform.Menu {
		if m, ok := mAny.(*Menu); ok {
			return m.snapshot()
		}
		return nil
	}
	host.StartDir = func() string { return startDir }
	host.StartExe = func() string { return startExe }
	host.Relaunch = App.Relaunch
	host.RelaunchArgs = relaunchArguments
	host.SetRelaunchArgs = func(args []string) { App.relaunchArgs = args }
	host.CurrentLocale = currentLocale
	host.ClearRecentLabel = func() string { return menuMessages().MenuClearRecent() }
	host.FireOpenURL = func(u string) { fire1(&App.onOpenURL, u) }
	host.FireOpenFile = func(p string) { fire1(&App.onOpenFile, p) }
	host.FireNotificationClick = func(id string) { fire1(&App.onNotificationClick, id) }
	host.DeliverArgs = deliverArgs
	host.URLArgs = urlArgs
	host.HandleScheme = handlesScheme
	host.ClipboardBusy = func() bool { return clipboardStopped || clipboardOperations != 0 }
	host.RefreshMenus = updateRecentMenus
	host.MakeTrayAnchor = func(native func() (platform.Tray, bool)) any {
		return &TrayAnchor{get: native}
	}
	host.SetWindowThumbBar = setWindowThumbBar
	host.WindowThumbButtons = windowThumbButtons
	host.SetTestBackend = func(b platform.Backend) {
		backendOnce.Do(func() { theBackend = b })
	}
	host.SetStopGrace = func(d time.Duration) { stopGrace = d }
	host.FireQuitHook = func() { fire(&App.onQuit) }
	host.DrainLoop = loop.drain
	host.SetReadyForTest = func(ready bool) []func() {
		App.mu.Lock()
		defer App.mu.Unlock()
		App.ready = ready
		pending := App.whenReady
		if ready {
			App.whenReady = nil
		}
		return pending
	}
	host.SetClipboardStoppedForTest = func(stopped bool) { clipboardStopped = stopped }
}

var (
	backendOnce sync.Once
	theBackend  platform.Backend
)

// backend returns the platform backend, creating it on first use.
func backend() platform.Backend {
	backendOnce.Do(func() { theBackend = newBackend() })
	return theBackend
}
