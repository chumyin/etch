package etch

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/platform"
)

// IsPanel reports whether the window was created with
// WindowOptions.Panel.
func (w *Window) IsPanel() bool { return w.panel }

// IsVisible reports whether the window is shown: Show or ShowInactive
// (or WindowOptions) showed it and Hide did not hide it since. A
// minimized window is still shown, on every platform, as is one on
// another desktop or covered by other windows. To ask whether it is
// minimized, use IsMinimized.
func (w *Window) IsVisible() bool { return get(w, platform.Window.IsVisible) }

// Focus focuses the window.
func (w *Window) Focus() { w.do(platform.Window.Focus) }

// Blur removes focus from the window.
func (w *Window) Blur() { w.do(platform.Window.Blur) }

// IsFocused reports whether the window has keyboard focus.
func (w *Window) IsFocused() bool { return get(w, platform.Window.IsFocused) }

// CornerRadius returns the radius, in DIPs, that the window's corners are
// rounded to on screen, for content inset from its edges to round its own
// corners concentric with them: a card inset by d takes CornerRadius less
// d. On macOS it is the window's WindowOptions.CornerRadius, or the one
// the system draws the window with, which depends on the system
// and the title bar (on macOS 26, 26 with TitleBarHiddenInset's toolbar
// and 16 without one); on Windows 11, the 8 of its rounded windows. It is 0
// where the corners are square (full screen, a maximized window on Windows,
// Linux) or the system does not tell it: a transparent frameless window on
// Windows 10 rounds its content's corners itself, at its
// WindowOptions.CornerRadius, as the system keeps them square.
func (w *Window) CornerRadius() float64 { return get(w, platform.Window.CornerRadius) }

// Minimize minimizes the window.
func (w *Window) Minimize() { w.do(platform.Window.Minimize) }

// IsMinimized reports whether the window is minimized.
func (w *Window) IsMinimized() bool { return get(w, platform.Window.IsMinimized) }

// Maximize maximizes the window.
func (w *Window) Maximize() { w.do(platform.Window.Maximize) }

// Unmaximize restores a maximized window.
func (w *Window) Unmaximize() { w.do(platform.Window.Unmaximize) }

// ToggleMaximize maximizes the window or restores it if it is maximized.
func (w *Window) ToggleMaximize() {
	w.do(func(n platform.Window) {
		if n.IsMaximized() {
			n.Unmaximize()
		} else {
			n.Maximize()
		}
	})
}

// IsMaximized reports whether the window is maximized.
func (w *Window) IsMaximized() bool { return get(w, platform.Window.IsMaximized) }

// Restore restores a minimized window.
func (w *Window) Restore() { w.do(platform.Window.Restore) }

// SetFullScreen enters or leaves full screen.
func (w *Window) SetFullScreen(v bool) {
	w.do(func(n platform.Window) { n.SetFullScreen(v) })
}

// ToggleFullScreen enters full screen or leaves it.
func (w *Window) ToggleFullScreen() {
	w.do(func(n platform.Window) { n.SetFullScreen(!n.IsFullScreen()) })
}

// IsFullScreen reports whether the window is in full screen.
func (w *Window) IsFullScreen() bool { return get(w, platform.Window.IsFullScreen) }

// Center moves the window to the center of its screen.
func (w *Window) Center() { w.do(platform.Window.Center) }

// SetTitle sets the native window title.
func (w *Window) SetTitle(title string) {
	w.do(func(n platform.Window) {
		w.stateMu.Lock()
		w.title = title
		w.stateMu.Unlock()
		w.applyTitle(n)
	})
}

// Title returns the window title, without the mark of an edited document
// (see SetDocumentEdited).
func (w *Window) Title() string {
	w.stateMu.RLock()
	defer w.stateMu.RUnlock()
	if w.destroyed.Load() {
		return ""
	}
	return w.title
}

// SetRepresentedFile tells which file the window shows, "" for none. On
// macOS the title bar shows its icon, which the user can drag, and
// Command-clicking the title lists the folders it is in. Other platforms
// show nothing.
func (w *Window) SetRepresentedFile(path string) {
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	w.do(func(n platform.Window) {
		w.stateMu.Lock()
		w.representedFile = path
		w.stateMu.Unlock()
		n.SetRepresentedFile(path)
	})
}

// RepresentedFile returns the path SetRepresentedFile set.
func (w *Window) RepresentedFile() string {
	w.stateMu.RLock()
	defer w.stateMu.RUnlock()
	if w.destroyed.Load() {
		return ""
	}
	return w.representedFile
}

// SetDocumentEdited tells whether the window's document has unsaved
// changes: a dot in the close button on macOS, and a "*" before the title
// on Linux and Windows, as Notepad and gedit show it.
func (w *Window) SetDocumentEdited(edited bool) {
	w.do(func(n platform.Window) {
		w.stateMu.Lock()
		changed := w.documentEdited != edited
		w.documentEdited = edited
		w.stateMu.Unlock()
		if !changed {
			return
		}
		n.SetDocumentEdited(edited)
		w.applyTitle(n)
	})
}

// IsDocumentEdited reports what SetDocumentEdited set.
func (w *Window) IsDocumentEdited() bool {
	w.stateMu.RLock()
	defer w.stateMu.RUnlock()
	if w.destroyed.Load() {
		return false
	}
	return w.documentEdited
}

// applyTitle gives the native window its title, marked when the document
// is edited where the title bar has no other mark. Main thread only.
func (w *Window) applyTitle(n platform.Window) {
	title := w.title
	if w.documentEdited && runtime.GOOS != "darwin" {
		title = "*" + title
	}
	n.SetTitle(title)
}

// SetBounds moves and resizes the window.
func (w *Window) SetBounds(r Rectangle) {
	w.do(func(n platform.Window) { n.SetBounds(platform.Rect(r)) })
}

// Bounds returns the position and size of the window.
func (w *Window) Bounds() Rectangle {
	return get(w, func(n platform.Window) Rectangle { return Rectangle(n.Bounds()) })
}

// SetContentBounds moves and resizes the window so the content area has the
// given bounds.
func (w *Window) SetContentBounds(r Rectangle) {
	w.do(func(n platform.Window) { n.SetContentBounds(platform.Rect(r)) })
}

// ContentBounds returns the bounds of the content area.
func (w *Window) ContentBounds() Rectangle {
	return get(w, func(n platform.Window) Rectangle { return Rectangle(n.ContentBounds()) })
}

// SetSize resizes the window.
func (w *Window) SetSize(width, height int) {
	w.do(func(n platform.Window) {
		if w.setFlyoutSize(width, height) {
			return
		}
		b := n.Bounds()
		b.Width, b.Height = width, height
		n.SetBounds(b)
	})
}

// Size returns the size of the window.
func (w *Window) Size() (width, height int) {
	b := w.Bounds()
	return b.Width, b.Height
}

// SetContentSize resizes the window so the content area has the given size,
// in the window's DIPs.
func (w *Window) SetContentSize(width, height int) {
	w.do(func(n platform.Window) {
		if w.setFlyoutSize(width, height) {
			return
		}
		b := n.ContentBounds()
		b.Width, b.Height = width, height
		n.SetContentBounds(b)
	})
}

// ContentSize returns the size of the content area, in the window's DIPs.
func (w *Window) ContentSize() (width, height int) {
	b := w.ContentBounds()
	return b.Width, b.Height
}

// SetPosition moves the window's top-left corner.
func (w *Window) SetPosition(x, y int) {
	w.do(func(n platform.Window) {
		b := n.Bounds()
		b.X, b.Y = x, y
		n.SetBounds(b)
	})
}

// Position returns the window's top-left corner.
func (w *Window) Position() (x, y int) {
	b := w.Bounds()
	return b.X, b.Y
}

// SetMinimumSize limits how small the window can be resized; 0 means no
// limit.
func (w *Window) SetMinimumSize(width, height int) {
	w.do(func(n platform.Window) { n.SetMinimumSize(platform.Size{Width: width, Height: height}) })
}

// MinSize implements content.WindowHost.
func (w *Window) MinSize(width, height int) { w.SetMinimumSize(width, height) }

// SetMaximumSize limits how large the window can be resized; 0 means no
// limit.
func (w *Window) SetMaximumSize(width, height int) {
	w.do(func(n platform.Window) { n.SetMaximumSize(platform.Size{Width: width, Height: height}) })
}

// MaxSize implements content.WindowHost.
func (w *Window) MaxSize(width, height int) { w.SetMaximumSize(width, height) }

var _ content.WindowHost = (*Window)(nil)

// SetResizable sets whether the user can resize the window.
func (w *Window) SetResizable(v bool) { w.do(func(n platform.Window) { n.SetResizable(v) }) }

// IsResizable reports whether the user can resize the window.
func (w *Window) IsResizable() bool { return get(w, platform.Window.IsResizable) }

// SetMovable sets whether the user can move the window.
func (w *Window) SetMovable(v bool) { w.do(func(n platform.Window) { n.SetMovable(v) }) }

// IsMovable reports whether the user can move the window.
func (w *Window) IsMovable() bool { return get(w, platform.Window.IsMovable) }

// SetMinimizable sets whether the window can be minimized.
func (w *Window) SetMinimizable(v bool) { w.do(func(n platform.Window) { n.SetMinimizable(v) }) }

// IsMinimizable reports whether the window can be minimized.
func (w *Window) IsMinimizable() bool { return get(w, platform.Window.IsMinimizable) }

// SetMaximizable sets whether the window can be maximized.
func (w *Window) SetMaximizable(v bool) { w.do(func(n platform.Window) { n.SetMaximizable(v) }) }

// IsMaximizable reports whether the window can be maximized.
func (w *Window) IsMaximizable() bool { return get(w, platform.Window.IsMaximizable) }

// SetClosable sets whether the user can close the window.
func (w *Window) SetClosable(v bool) { w.do(func(n platform.Window) { n.SetClosable(v) }) }

// IsClosable reports whether the user can close the window.
func (w *Window) IsClosable() bool { return get(w, platform.Window.IsClosable) }

// SetAlwaysOnTop keeps the window above other windows.
func (w *Window) SetAlwaysOnTop(v bool) { w.do(func(n platform.Window) { n.SetAlwaysOnTop(v) }) }

// IsAlwaysOnTop reports whether the window stays above other windows.
func (w *Window) IsAlwaysOnTop() bool { return get(w, platform.Window.IsAlwaysOnTop) }

// SetBackgroundColor sets the color shown behind the window content, in the
// syntax of WindowOptions.BackgroundColor.
func (w *Window) SetBackgroundColor(color string) error {
	bg, err := parseBackground(color)
	if err != nil {
		return err
	}
	w.do(func(n platform.Window) {
		w.background = &bg
		n.SetBackgroundColor(*w.backgroundColor())
	})
	return nil
}

// SetOpacity sets the window opacity between 0 and 1.
func (w *Window) SetOpacity(v float64) {
	w.do(func(n platform.Window) { n.SetOpacity(min(max(v, 0), 1)) })
}

// Opacity returns the window opacity.
func (w *Window) Opacity() float64 { return get(w, platform.Window.Opacity) }

// SetHasShadow sets whether the window has a shadow. On Linux a window
// keeps the shadow it was created with (DisableShadow).
func (w *Window) SetHasShadow(v bool) { w.do(func(n platform.Window) { n.SetHasShadow(v) }) }

// HasShadow reports whether the window has a shadow.
func (w *Window) HasShadow() bool { return get(w, platform.Window.HasShadow) }

// SetIgnoreMouseEvents makes the window transparent to mouse events. It
// wins over SetInputRegion.
func (w *Window) SetIgnoreMouseEvents(v bool) {
	w.do(func(n platform.Window) { n.SetIgnoreMouseEvents(v) })
}

// IgnoresMouseEvents reports whether the window lets the mouse through, as
// SetIgnoreMouseEvents or WindowOptions.IgnoreMouseEvents made it. A
// window with an input region (SetInputRegion) takes the mouse on a part
// of it, and does not ignore it.
func (w *Window) IgnoresMouseEvents() bool { return get(w, platform.Window.IgnoresMouseEvents) }

// SetInputRegion limits the part of the window that takes the mouse to
// rects, in DIPs from the top-left corner of its content: presses, moves
// and the wheel elsewhere go through to what is behind the window, as
// with SetIgnoreMouseEvents, another app's window or the desktop.
//
// nil gives the window all of it back, as it starts; an empty slice none
// of it. Rectangles without area are dropped. Set the region again as
// what takes clicks moves or changes size.
//
// On Linux, the window's input shape is the region (X11's SHAPE
// extension, Wayland's input region). macOS and Windows shape no window's
// input: the window takes the mouse or lets all of it through, switched
// as the pointer comes into the region or leaves it, which macOS tells as
// it moves and Windows is asked at each tick of its clock (15.6 ms) while
// the window shows. A button held keeps it as it is, so that a drag that
// started on an element ends there; the release settles it.
func (w *Window) SetInputRegion(rects []Rectangle) {
	var region []platform.Rect
	if rects != nil {
		region = make([]platform.Rect, 0, len(rects))
		for _, r := range rects {
			if r.Width > 0 && r.Height > 0 {
				region = append(region, platform.Rect(r))
			}
		}
	}
	w.do(func(n platform.Window) {
		if n, ok := n.(platform.InputRegionWindow); ok {
			n.SetInputRegion(region)
		}
	})
}

// SetActiveAppearance keeps the window drawn as active, the key window of
// the app in front, while it is not (macOS): its controls and material keep
// their active look, as the clear Liquid Glass (VibrancyGlassClear) stays
// clear in a panel floating over another app, which never is active and
// whose glass the system would frost. It uses AppKit's private
// _setForceMainAppearance:, which a later macOS may drop: the window then
// looks as any other, but for its NSVisualEffectView material. Apps for
// the Mac App Store should not call it.
func (w *Window) SetActiveAppearance(v bool) {
	w.do(func(n platform.Window) {
		n.SetActiveAppearance(v)
		w.keepActive = v
		scheduleActive()
	})
}

// SetWindowButtonsTheme draws the window controls of a window with a
// hidden title bar (TitleBarStyle) for a light or a dark background,
// whatever the app's appearance: ThemeDark draws light glyphs, ThemeLight
// dark ones, and ThemeSystem follows the app's appearance again
// (Theme.SetSource). Windows only: the traffic lights of macOS and GTK's
// title buttons on Linux keep the app's appearance.
func (w *Window) SetWindowButtonsTheme(s ThemeSource) {
	if s == "" {
		s = ThemeSystem
	}
	w.do(func(n platform.Window) { n.SetWindowButtonsTheme(string(s)) })
}

// SetContentProtection keeps the window content out of screenshots and
// screen recordings.
func (w *Window) SetContentProtection(v bool) {
	w.do(func(n platform.Window) { n.SetContentProtection(v) })
}

// SetVibrancy sets the material behind the window content; VibrancyNone
// removes it. On Windows, it changes the material of a window created with
// one, and shows none in other windows. See WindowOptions.Vibrancy.
func (w *Window) SetVibrancy(v Vibrancy) {
	w.do(func(n platform.Window) {
		n.SetVibrancy(string(v))
		if c := w.conn.Load(); c != nil {
			c.Env.ShowsMaterial = c.Host != nil && c.Host.ShowsMaterial()
			if c.EnvChanged != nil {
				c.EnvChanged(c.Env, content.EnvVibrancy)
				return
			}
		}
		w.Invalidate()
	})
}

// SetVibrancyTint tints the window's material, in the syntax of
// BackgroundColor, or "" to remove the tint. Only macOS 26's Liquid Glass
// takes one; other materials and platforms ignore it. See
// WindowOptions.VibrancyTint.
func (w *Window) SetVibrancyTint(color string) error {
	tint, err := backgroundOption(color)
	if err != nil {
		return err
	}
	w.do(func(n platform.Window) {
		w.vibrancyTint = tint
		n.SetVibrancyTint(w.vibrancyTintColor())
	})
	return nil
}

// ProgressState is the state of a progress bar; see ProgressBar.
type ProgressState string

// Progress states.
const (
	ProgressNone          ProgressState = ""
	ProgressNormal        ProgressState = "normal"
	ProgressIndeterminate ProgressState = "indeterminate"
	// ProgressPaused and ProgressError color the bar yellow and red on
	// Windows, and show it like ProgressNormal elsewhere.
	ProgressPaused ProgressState = "paused"
	ProgressError  ProgressState = "error"
)

// ProgressBar is the progress of a task, shown on the window's taskbar
// button (Windows), on the application's Dock icon (macOS) or on its
// launcher entry (Linux docks that implement the Unity launcher API, such
// as KDE Plasma's and Ubuntu's). The zero value shows no progress.
type ProgressBar struct {
	// State defaults to ProgressNormal when Value is above 0, else to
	// ProgressNone.
	State ProgressState
	// Value is the fraction done, between 0 and 1.
	Value float64
}

// SetProgressBar shows the progress of a task:
//
//	win.SetProgressBar(etch.ProgressBar{Value: done / total})
//	win.SetProgressBar(etch.ProgressBar{}) // done: remove it
//
// On macOS and Linux the progress belongs to the application: the window
// that set it last wins.
func (w *Window) SetProgressBar(p ProgressBar) {
	state, value := p.State, min(max(p.Value, 0), 1)
	if state == ProgressNone && p.Value > 0 {
		state = ProgressNormal
	}
	w.do(func(n platform.Window) { n.SetProgressBar(string(state), value) })
}

// FlashFrame draws the user's attention to the window, or stops doing so:
// its taskbar button flashes until it is focused (Windows), it is marked
// urgent (Linux), or the Dock icon bounces (macOS, while the app is not
// active).
func (w *Window) FlashFrame(flash bool) {
	w.do(func(n platform.Window) { n.FlashFrame(flash) })
}

// SetSkipTaskbar hides the window from the taskbar, or shows it there again
// (Linux, Windows). See WindowOptions.SkipTaskbar.
func (w *Window) SetSkipTaskbar(v bool) {
	w.do(func(n platform.Window) { n.SetSkipTaskbar(v) })
}

// SetVisibleOnAllWorkspaces shows the window on every workspace (macOS
// Spaces, Linux virtual desktops), or on the current one only. On macOS it
// also shows over other apps in full screen, even with DisableFullScreen,
// if the app is an accessory (ActivationPolicyAccessory, Dock.Hide): macOS
// shows no windows of regular apps there.
func (w *Window) SetVisibleOnAllWorkspaces(v bool) {
	w.do(func(n platform.Window) { n.SetVisibleOnAllWorkspaces(v) })
}

// SetIcon sets the icon of the window, shown in its title bar and taskbar
// button (Linux, Windows), from a PNG image; nil restores the application
// icon. macOS windows show no icon of their own.
func (w *Window) SetIcon(png []byte) error {
	var err error
	w.do(func(n platform.Window) { err = n.SetIcon(png) })
	return err
}

func setWindowThumbBar(win any, buttons []platform.ThumbButton, onClick func(int)) error {
	w, ok := win.(*Window)
	if !ok || w == nil {
		return errDestroyed
	}
	var err error
	w.do(func(n platform.Window) {
		tb, ok := n.(platform.ThumbBarWindow)
		if !ok {
			err = platform.ErrUnsupported
			return
		}
		if err = tb.SetThumbBar(buttons); err == nil {
			w.thumbButtons = buttons
			w.thumbClick = onClick
		}
	})
	return err
}

func windowThumbButtons(win any) []platform.ThumbButton {
	w, ok := win.(*Window)
	if !ok || w == nil {
		return nil
	}
	return onMainValue(func() []platform.ThumbButton { return slices.Clone(w.thumbButtons) })
}

// SetMenu sets the menu bar of this window (Linux, Windows). On macOS the
// menu bar belongs to the application; see Application.SetMenu.
func (w *Window) SetMenu(m *Menu) {
	onMain(func() {
		w.menu = m
		if w.native != nil {
			w.native.SetMenu(m.snapshot())
		}
	})
}

// SetAutoHideMenuBar keeps the menu bar of this window out of sight until
// the user presses Alt or F10, or shows it for good again (Linux,
// Windows). See WindowOptions.AutoHideMenuBar.
func (w *Window) SetAutoHideMenuBar(v bool) {
	w.do(func(n platform.Window) { n.SetAutoHideMenu(v) })
}

// NativeHandle returns the native window: NSWindow* on macOS, GtkWindow* on
// Linux and HWND on Windows.
func (w *Window) NativeHandle() uintptr { return get(w, platform.Window.Handle) }

// CapturePage returns a PNG screenshot of the window's rendered native UI.
func (w *Window) CapturePage() ([]byte, error) {
	if w.IsDestroyed() {
		return nil, errDestroyed
	}
	if !w.content {
		return nil, errNoContent
	}
	return w.captureContent()
}

var (
	errDestroyed = errors.New("etch: window has been destroyed")
	errNoContent = errors.New("etch: the window has no Content")
)
