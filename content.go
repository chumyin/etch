package etch

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"

	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/surface"
	"github.com/ekesti/etch/transfer"
)

// Content is what a window shows in place of a web page: a user interface
// Etch draws itself, on the GPU where it can. Package ui provides it:
//
//	etch.NewWindow(etch.WindowOptions{Title: "Counter", Content: ui.View(counter.View)})
type Content interface {
	// AttachContent connects the content to its window. NewWindow calls it
	// on the main thread; only Etch's own packages implement it.
	AttachContent(conn *surface.Conn)
}

// attachContent connects the window's Content to its surface. Main thread
// only.
func (w *Window) attachContent(content Content) {
	s := w.native.Surface()
	if s == nil {
		panic("etch: the backend " + backend().Name() + " created no surface for the window's Content")
	}
	w.conn = &surface.Conn{
		Surface: s,
		Window:  w,
		Env: surface.Env{
			Dark:          backend().Theme().IsDark(),
			Preferences:   backend().Theme().Preferences(),
			Locale:        App.Locale(),
			Region:        App.Region(),
			RightToLeft:   appRightToLeft(),
			UIFont:        backend().Theme().UIFont(),
			FontRendering: backend().Theme().FontRendering(),
			TitleBar: func() platform.TitleBar {
				if !w.hiddenTitleBar || w.native == nil {
					return platform.TitleBar{}
				}
				return w.native.TitleBar()
			}(),
			Active: w.active,
			ContentCorners: func() float64 {
				if fn := w.contentCorners(); fn != nil {
					return fn()
				}
				return 0
			}(),
		},
		ContentCorners: w.contentCorners(),
		Clipboard:      backend().Clipboard(),
		StartDataDrag:  w.startDataDrag,
		CancelDataDrag: w.cancelDataDrag,
		StartDrag: func() {
			if w.native != nil {
				w.native.StartDrag()
			}
		},
		TitleBarDoubleClicked: func() {
			if w.native != nil {
				w.native.TitleBarDoubleClicked()
			}
		},
		Escape:        w.escape,
		IsDark:        func() bool { return backend().Theme().IsDark() },
		Preferences:   func() platform.Preferences { return backend().Theme().Preferences() },
		Locale:        func() string { return App.Locale() },
		RightToLeft:   appRightToLeft,
		Region:        func() surface.Region { return App.Region() },
		UIFont:        func() string { return backend().Theme().UIFont() },
		FontRendering: func() platform.FontRendering { return backend().Theme().FontRendering() },
		TitleBar: func() platform.TitleBar {
			if !w.hiddenTitleBar || w.native == nil {
				return platform.TitleBar{}
			}
			return w.native.TitleBar()
		},
		Active: func() bool { return w.active },
		OpenURL: func(url string, done func(error)) {
			// The system may take a while, as Windows' shell does: not
			// in the frame.
			go func() {
				err := onMainValue(func() error { return backend().Shell().OpenExternal(url) })
				if done != nil {
					postMain(func() {
						if w.native != nil {
							done(err)
						}
					})
				}
			}()
		},
		Invalidate: w.Invalidate,
		Ready:      w.readyToShow,
		Post: func(fn func()) {
			postMain(func() {
				if w.native != nil {
					fn()
				}
			})
		},
		PlaceViews: w.placeViews,
		PopupMenu: func(m *platform.Menu, x, y float64, chosen func(int)) {
			pos := &platform.Point{X: int(math.Round(x)), Y: int(math.Round(y))}
			menu := NewMenu(contentMenu(m, chosen))
			// The menu waits for the user in a loop of its own: not in the
			// event that asked for it, which the surface is handling.
			postMain(func() {
				if w.native != nil {
					menu.popup(w, pos, m.RightToLeft)
				}
			})
		},
		Flyout: func(spec surface.FlyoutSpec, content surface.Content) surface.Flyout {
			return w.contentFlyout(spec, content)
		},
	}
	if f := w.fit; f != nil && f.native != nil && w.flyout != nil {
		f.native(w, w.conn)
	}
	content.AttachContent(w.conn)
}

// contentMenu returns the items of a context menu of the Content, whose
// Click passes the ID of the item to chosen.
func contentMenu(m *platform.Menu, chosen func(int)) []*MenuItem {
	items := make([]*MenuItem, 0, len(m.Items))
	for _, p := range m.Items {
		it := &MenuItem{
			Label: p.Label, Subtitle: p.Subtitle, Accelerator: p.Accelerator, ToolTip: p.ToolTip,
			Disabled: !p.Enabled, Hidden: !p.Visible, Checked: p.Checked, KeepOpen: p.KeepOpen,
			Badge: p.Badge, BadgeAlign: BadgeAlignment(p.BadgeAlign), BadgeShape: BadgeShape(p.BadgeShape),
			BadgeColor: hexColor(p.BadgeColor), BadgeTextColor: hexColor(p.BadgeTextColor), Swatch: hexColor(p.Swatch),
		}
		if p.Icon != nil {
			it.Icon = &MenuIcon{p.Icon}
		}
		switch p.Type {
		case platform.MenuItemSeparator:
			it.Type = MenuItemSeparator
		case platform.MenuItemCheckbox:
			it.Type = MenuItemCheckbox
		case platform.MenuItemRadio:
			it.Type = MenuItemRadio
		case platform.MenuItemSubmenu:
			it.Type = MenuItemSubmenu
			it.Submenu = []*MenuItem{}
			if p.Submenu != nil {
				it.Submenu, it.Palette = contentMenu(p.Submenu, chosen), p.Submenu.Palette
			}
		}
		id := p.ID
		it.Click = func(*MenuItem, *Window) { chosen(id) }
		items = append(items, it)
	}
	return items
}

// hexColor writes c as menuColor reads it, "" for nil.
func hexColor(c *platform.Color) string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

// contentFlyout opens a flyout for the window's Content (surface.Conn.Flyout):
// a focusable flyout of the window, or of the flyout spec.Parent, that fits
// its content and casts the system's shadow, hidden until shown.
func (w *Window) contentFlyout(spec surface.FlyoutSpec, content surface.Content) surface.Flyout {
	parent := w
	if p, ok := spec.Parent.(*flyoutOfContent); ok {
		parent = p.w
	}
	a := spec.Anchor
	var material Vibrancy
	if spec.Material {
		material = VibrancyMenu
	}
	f := NewFlyout(FlyoutOptions{
		Parent: parent,
		Anchor: Rectangle{
			X: int(math.Round(a[0])), Y: int(math.Round(a[1])),
			Width: int(math.Round(a[2])), Height: int(math.Round(a[3])),
		},
		Placement:    Placement(spec.Placement),
		Gap:          spec.Gap,
		FitContent:   true,
		Focusable:    true,
		Shadow:       true,
		Hidden:       true,
		Vibrancy:     material,
		CornerRadius: int(math.Round(spec.Radius)),
		FadeIn:       spec.FadeIn,
		Content:      content,
	})
	return &flyoutOfContent{f}
}

// flyoutOfContent is a flyout contentFlyout opened.
type flyoutOfContent struct{ w *Window }

func (f *flyoutOfContent) Show(focus bool) {
	if focus {
		f.w.Show()
	} else {
		f.w.ShowInactive()
	}
}
func (f *flyoutOfContent) Focus()            { f.w.Focus() }
func (f *flyoutOfContent) Invalidate()       { f.w.Invalidate() }
func (f *flyoutOfContent) Close()            { f.w.Close() }
func (f *flyoutOfContent) OnClose(fn func()) { f.w.OnClosed(fn) }

// Invalidate redraws the window's Content, as after a change of the state
// its user interface shows. It is safe from any goroutine; calls made
// before the next frame make one frame. It does nothing for a web page.
func (w *Window) Invalidate() {
	if !w.content || !w.invalidating.CompareAndSwap(false, true) {
		return
	}
	postMain(func() {
		w.invalidating.Store(false)
		w.contentChanged()
	})
}

// Update runs fn on the main thread, where the window's Content builds its
// user interface, then redraws the Content. Goroutines change the state
// the interface shows through it:
//
//	go func() {
//		items := load()
//		win.Update(func() { app.items = items })
//	}()
//
// It returns without waiting for fn. The Content builds again after every
// call, whether fn changed the state or not. A goroutine that polls data
// that rarely changes, as a counter or a status, compares it on the main
// thread with RunOnMain, which redraws nothing, and calls Invalidate when
// it changed:
//
//	etch.RunOnMain(func() {
//		if n != app.connections {
//			app.connections = n
//			win.Invalidate()
//		}
//	})
func (w *Window) Update(fn func()) {
	postMain(func() {
		fn()
		w.contentChanged()
	})
}

// contentChanged asks the Content for a frame built anew, on the main
// thread, after the app changed its state.
func (w *Window) contentChanged() {
	switch {
	case w.conn == nil || w.native == nil:
	case w.conn.Changed != nil:
		w.conn.Changed()
	default:
		w.conn.Surface.RequestFrame()
	}
}

// captureContent renders the Content into a PNG image.
func (w *Window) captureContent() ([]byte, error) {
	var (
		width, height int
		pix           []byte
	)
	ok := false
	onMain(func() {
		if w.conn != nil && w.conn.Capture != nil {
			width, height, pix = w.conn.Capture()
			ok = true
		}
	})
	if !ok {
		return nil, errDestroyed
	}
	if width == 0 || height == 0 {
		return nil, errors.New("etch: the window's content has no size")
	}
	img := &image.RGBA{Pix: pix, Stride: 4 * width, Rect: image.Rect(0, 0, width, height)}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SurfaceEvent passes the surface's events to the Content, noting while it
// draws a frame (framing). Files the Content does not take go to
// OnFileDrop, when it has listeners.
func (h *windowHandler) SurfaceEvent(ev platform.SurfaceEvent) bool {
	if ev.Kind == platform.SurfaceFrame {
		framing := h.w.framing
		h.w.framing = true
		defer func() {
			h.w.framing = framing
			if !framing && h.w.showLater {
				// The frame waited handling events (Secrets.Get), where
				// the settleShow NewWindow posted ran and left the
				// window to show: it shows on the next turn.
				postMain(h.w.settleShow)
			}
		}()
	}
	resolveDataDrag(ev.Drag)
	c := h.w.conn
	if c == nil || c.Event == nil {
		return false
	}
	if c.Event(ev) {
		return true
	}
	if d := ev.Drag; d != nil {
		switch ev.Kind {
		case platform.DataDragLeave:
			c.Event(platform.SurfaceEvent{Kind: platform.FileDragLeave})
		case platform.DataDragOver, platform.DataDrop:
			if d.HasFiles || slices.Contains(d.Offer.Formats, transfer.FileList) {
				d.Operation = transfer.Negotiate(d.Offer.Operations, transfer.Copy, d.Offer.Suggested)
				if d.Operation == transfer.None {
					return false
				}
				fileEvent := platform.SurfaceEvent{Kind: platform.FileDragOver, X: ev.X, Y: ev.Y}
				if ev.Kind == platform.DataDrop {
					fileEvent.Kind = platform.FileDrop
					paths := ev.Files
					if len(paths) == 0 {
						paths, _ = d.Data.Files()
					}
					if len(paths) == 0 {
						d.Operation = transfer.None
						return false
					}
					fileEvent.Files = paths
				}
				d.Formats = []transfer.Format{transfer.FileList}
				if h.SurfaceEvent(fileEvent) {
					return true
				}
			}
		}
		d.Operation = transfer.None
	}
	switch ev.Kind {
	case platform.FileDragOver:
		return h.w.onFileDrop.len() > 0
	case platform.FileDrop:
		if h.w.onFileDrop.len() == 0 {
			return false
		}
		fire1(&h.w.onFileDrop, &FileDropEvent{Paths: ev.Files, X: int(ev.X), Y: int(ev.Y)})
		return true
	}
	return false
}

// contentCommand performs an edit command (an Edit menu role: "copy",
// "paste", …) in the window's native UI. Main thread only.
func (w *Window) contentCommand(cmd string) {
	(&windowHandler{w}).SurfaceEvent(platform.SurfaceEvent{Kind: platform.SurfaceCommand, Text: cmd})
}

// detachContent tells the Content its window closed. Main thread only.
func (w *Window) detachContent() {
	if c := w.conn; c != nil {
		w.conn = nil
		if c.Detach != nil {
			c.Detach()
		}
	}
}

// contentThemeChanged tells the Contents of the windows that the system
// appearance changed. Main thread only.
// contentLocaleChanged tells the windows of native UI that the language
// the app shows or the regional formats changed, which they draw anew.
// Main thread only.
func contentLocaleChanged() {
	locale, region, rtl := App.Locale(), App.Region(), appRightToLeft()
	for _, w := range Windows() {
		if c := w.conn; c != nil {
			c.Env.Locale, c.Env.Region, c.Env.RightToLeft = locale, region, rtl
			if c.LocaleChanged != nil {
				c.LocaleChanged()
			}
			if c.EnvChanged != nil {
				c.EnvChanged(c.Env)
			}
		}
	}
}

func contentThemeChanged() {
	th := backend().Theme()
	dark, prefs, uiFont, fontRendering := th.IsDark(), th.Preferences(), th.UIFont(), th.FontRendering()
	for _, w := range Windows() {
		if c := w.conn; c != nil {
			c.Env.Dark, c.Env.Preferences, c.Env.UIFont, c.Env.FontRendering = dark, prefs, uiFont, fontRendering
			if c.ThemeChanged != nil {
				c.ThemeChanged()
			}
			if c.EnvChanged != nil {
				c.EnvChanged(c.Env)
			}
		}
	}
}

// placeViews positions and clips embedded native/plugin views inside the
// window's surface. Main thread only.
func (w *Window) placeViews(views []platform.ViewPlacement) {
	if s, ok := w.native.(platform.ViewSurface); ok {
		s.PlaceViews(views)
	}
}
