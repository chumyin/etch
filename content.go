package etch

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"

	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/transfer"
)

// Content is what a window shows: a user interface rendered by Etch.
type Content interface {
	// AttachContent connects the content to its window. NewWindow calls it
	// on the main thread; only Etch's own packages implement it.
	AttachContent(conn *content.Conn)
}

// attachContent connects the window's Content to its surface. Main thread
// only.
func (w *Window) attachContent(ct Content) {
	s := w.native.Surface()
	if s == nil {
		panic("etch: the backend " + backend().Name() + " created no surface for the window's Content")
	}
	w.conn = &content.Conn{
		Surface: s,
		Window:  w,
		Env: content.Env{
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
			Active:         w.active,
			ContentCorners: w.contentCorners(),
		},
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
		Escape: w.escape,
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
		Flyout: func(spec content.FlyoutSpec, ct content.Content) content.Flyout {
			return w.contentFlyout(spec, ct)
		},
	}
	if f := w.fit; f != nil && f.native != nil && w.flyout != nil {
		f.native(w, w.conn)
	}
	ct.AttachContent(w.conn)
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

// contentFlyout opens a flyout for the window's Content (content.Conn.Flyout):
// a focusable flyout of the window, or of the flyout spec.Parent, that fits
// its content and casts the system's shadow, hidden until shown.
func (w *Window) contentFlyout(spec content.FlyoutSpec, ct content.Content) content.Flyout {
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
		Content:      ct,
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

// MarkDirty marks scope on the window's Content and coalesces a redraw.
// Safe from any goroutine.
func (w *Window) MarkDirty(scope content.DirtyScope) {
	if !w.content {
		return
	}
	if c := w.conn; c != nil {
		c.MarkDirty(scope)
	}
	w.Invalidate()
}

// Invalidate redraws the window's Content, as after a change of the state
// its user interface shows. It is safe from any goroutine; calls made
// before the next frame make one frame.
func (w *Window) Invalidate() {
	if !w.content || !w.invalidating.CompareAndSwap(false, true) {
		return
	}
	postMain(func() {
		w.invalidating.Store(false)
		w.contentChanged()
	})
}

// Update runs fn on the main thread and coalesces a rebuild of the Content.
func (w *Window) Update(fn func()) {
	postMain(func() {
		fn()
		w.MarkDirty(content.DirtyTree)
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

// contentLocaleChanged tells the windows of native UI that the language
// the app shows or the regional formats changed, which they draw anew.
// Main thread only.
func contentLocaleChanged() {
	locale, region, rtl := App.Locale(), App.Region(), appRightToLeft()
	withWindowsSnapshot(func(list []*Window) {
		for _, w := range list {
			if c := w.conn; c != nil {
				var mask content.EnvMask
				if c.Env.Locale != locale {
					c.Env.Locale = locale
					mask |= content.EnvLocale
				}
				if c.Env.Region != region {
					c.Env.Region = region
					mask |= content.EnvRegion
				}
				if c.Env.RightToLeft != rtl {
					c.Env.RightToLeft = rtl
					mask |= content.EnvRightToLeft
				}
				if mask != 0 && c.EnvChanged != nil {
					c.EnvChanged(c.Env, mask)
				}
			}
		}
	})
}

// contentThemeChanged tells the Contents of the windows that the system
// appearance changed. Main thread only.
func contentThemeChanged() {
	th := backend().Theme()
	dark := Theme.readDark()
	prefs := th.Preferences()
	Theme.cachePreferences(prefs)
	uiFont, fontRendering := th.UIFont(), th.FontRendering()
	withWindowsSnapshot(func(list []*Window) {
		for _, w := range list {
			if c := w.conn; c != nil {
				var mask content.EnvMask
				if c.Env.Dark != dark {
					c.Env.Dark = dark
					mask |= content.EnvDark
				}
				if c.Env.Preferences != prefs {
					c.Env.Preferences = prefs
					mask |= content.EnvPreferences
				}
				if c.Env.UIFont != uiFont {
					c.Env.UIFont = uiFont
					mask |= content.EnvUIFont
				}
				if c.Env.FontRendering != fontRendering {
					c.Env.FontRendering = fontRendering
					mask |= content.EnvFontRendering
				}
				if mask != 0 && c.EnvChanged != nil {
					c.EnvChanged(c.Env, mask)
				}
			}
		}
	})
}

// placeViews positions and clips embedded native/plugin views inside the
// window's surface. Main thread only.
func (w *Window) placeViews(views []platform.ViewPlacement) {
	if s, ok := w.native.(platform.ViewSurface); ok {
		s.PlaceViews(views)
	}
}
