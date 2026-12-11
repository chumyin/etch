package uitest

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// MockFlyoutHost captures OS flyouts opened by a TestView through the real
// content.Conn.Flyout bridge without exposing test hooks on ui.View.
type MockFlyoutHost struct {
	Opened []*MockFlyout
}

// MockFlyout represents one OS flyout window opened by a TestView.
type MockFlyout struct {
	Spec    ui.FlyoutSpec
	Parent  *MockFlyout
	Surface *rt.Surface
	Width   float64
	Height  float64
	Shown   bool
	Closed  bool

	conn    *content.Conn
	onClose []func()
}

// EnableFlyouts attaches a mock OS flyout host to tv via its real Surface
// content.Conn.Flyout bridge so external tests can verify OS flyout menus.
func (tv *TestView) EnableFlyouts() *MockFlyoutHost {
	host := &MockFlyoutHost{}
	surf := tv.Harness.Surface
	env := surf.Env()
	surf.AttachContent(&content.Conn{
		Env: env,
		Flyout: func(spec content.FlyoutSpec, ct content.Content) content.Flyout {
			var parent *MockFlyout
			if p, ok := spec.Parent.(*MockFlyout); ok {
				parent = p
			}
			f := &MockFlyout{
				Spec: ui.FlyoutSpec{
					Anchor:    geom.RectF{X: spec.Anchor[0], Y: spec.Anchor[1], W: spec.Anchor[2], H: spec.Anchor[3]},
					Placement: spec.Placement,
					Gap:       spec.Gap,
					Material:  spec.Material,
					Radius:    float32(spec.Radius),
					FadeIn:    spec.FadeIn,
					NoFocus:   spec.NoFocus,
					Popover:   spec.Popover,
					NoShadow:  spec.NoShadow,
					MinWidth:  spec.MinWidth,
					MinHeight: spec.MinHeight,
					MaxWidth:  spec.MaxWidth,
					MaxHeight: spec.MaxHeight,
				},
				Parent: parent,
				Width:  360,
				Height: 320,
			}
			childEnv := env
			childEnv.ShowsMaterial = spec.Material
			childEnv.AccessibilityOn = true
			f.conn = &content.Conn{
				Env:         childEnv,
				FitWidth:    func() (float64, float64) { return float64(spec.MinWidth), float64(spec.MaxWidth) },
				ContentSize: func(w, h float64) { f.Width, f.Height = w, h },
			}
			if s, ok := ct.(*rt.Surface); ok {
				f.Surface = s
			}
			ct.AttachContent(f.conn)
			host.Opened = append(host.Opened, f)
			return f
		},
	})
	return host
}

func (f *MockFlyout) Show(focus bool) {
	f.Shown = true
	if f.conn != nil && f.conn.Fit != nil {
		f.conn.Fit()
	}
	f.StepFrame()
}
func (f *MockFlyout) Focus() {}
func (f *MockFlyout) SetAnchor(a [4]float64) {
	f.Spec.Anchor = geom.RectF{X: a[0], Y: a[1], W: a[2], H: a[3]}
}
func (f *MockFlyout) Invalidate() {
	if f.conn != nil && f.conn.Changed != nil {
		f.conn.Changed()
	}
	f.StepFrame()
}
func (f *MockFlyout) Close() {
	if f.Closed {
		return
	}
	f.Closed = true
	if f.conn != nil && f.conn.Detach != nil {
		f.conn.Detach()
	}
	for _, fn := range append([]func(){}, f.onClose...) {
		fn()
	}
}
func (f *MockFlyout) OnClose(fn func()) { f.onClose = append(f.onClose, fn) }

// StepFrame drives a layout/emit/render tick on the flyout's child surface.
func (f *MockFlyout) StepFrame() {
	if f.Surface == nil || f.Closed {
		return
	}
	if f.Width > 0 && f.Height > 0 {
		f.Surface.Resize(float32(f.Width), float32(f.Height), f.Surface.Scale())
	}
	f.Surface.StepFrame(0, 0)
}

// DispatchEvent delivers an input event to the flyout's child view.
func (f *MockFlyout) DispatchEvent(ev input.SurfaceEvent) {
	if f.conn != nil && f.conn.Event != nil && !f.Closed {
		f.conn.Event(driver.SurfaceEvent(ev))
	}
}

// AccessTree returns the flyout's current accessibility tree snapshot.
func (f *MockFlyout) AccessTree() *input.AccessTree {
	if f.Surface == nil {
		return nil
	}
	return f.Surface.AccessTree()
}
