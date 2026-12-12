package uitest

import (
	"github.com/ekesti/etch/gfx/geom"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/ui"
)

// MockFlyoutHost captures OS flyouts opened by a TestView through the real
// Surface flyout host bridge without exposing test hooks on ui.View.
type MockFlyoutHost struct {
	Opened []*MockFlyout
}

// MockFlyout represents one OS flyout window opened by a TestView.
type MockFlyout struct {
	Spec    ui.FlyoutSpec
	Parent  *MockFlyout
	surface *rt.Surface
	Width   float64
	Height  float64
	Shown   bool
	Closed  bool

	fit      func() bool
	changed  func()
	dispatch func(osinput.SurfaceEvent)
	detach   func()
	onClose  []func()
}

// EnableFlyouts attaches a mock OS flyout host to tv via its real Surface
// flyout host bridge so external tests can verify OS flyout menus.
func (tv *TestView) EnableFlyouts() *MockFlyoutHost {
	host := &MockFlyoutHost{}
	surf := tv.harness.surface
	env := surf.Env()
	surf.AttachFlyoutHost(env, func(spec rt.FlyoutSpec, child *rt.Surface) rt.Flyout {
		var parent *MockFlyout
		if p, ok := spec.Parent.(*MockFlyout); ok {
			parent = p
		}
		f := &MockFlyout{
			Spec: ui.FlyoutSpec{
				Anchor:    geom.RectF{X: spec.Anchor[0], Y: spec.Anchor[1], W: spec.Anchor[2], H: spec.Anchor[3]},
				Placement: ui.Placement(spec.Placement),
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
			Parent:  parent,
			surface: child,
			Width:   360,
			Height:  320,
		}
		childEnv := env
		childEnv.ShowsMaterial = spec.Material
		childEnv.AccessibilityOn = true
		if child != nil {
			f.fit, f.changed, f.dispatch, f.detach = child.AttachFlyoutChild(
				childEnv,
				func() (float64, float64) { return float64(spec.MinWidth), float64(spec.MaxWidth) },
				func(w, h float64) { f.Width, f.Height = w, h },
			)
		}
		host.Opened = append(host.Opened, f)
		return f
	})
	return host
}

func (f *MockFlyout) Show(focus bool) {
	f.Shown = true
	if f.fit != nil {
		f.fit()
	}
	f.StepFrame()
}
func (f *MockFlyout) Focus() {}
func (f *MockFlyout) SetAnchor(a [4]float64) {
	f.Spec.Anchor = geom.RectF{X: a[0], Y: a[1], W: a[2], H: a[3]}
}
func (f *MockFlyout) Invalidate() {
	if f.changed != nil {
		f.changed()
	}
	f.StepFrame()
}
func (f *MockFlyout) Close() {
	if f.Closed {
		return
	}
	f.Closed = true
	if f.detach != nil {
		f.detach()
	}
	for _, fn := range append([]func(){}, f.onClose...) {
		fn()
	}
}
func (f *MockFlyout) OnClose(fn func()) { f.onClose = append(f.onClose, fn) }

// StepFrame drives a layout/emit/render tick on the flyout's child surface.
func (f *MockFlyout) StepFrame() {
	if f.surface == nil || f.Closed {
		return
	}
	if f.Width > 0 && f.Height > 0 {
		f.surface.Resize(float32(f.Width), float32(f.Height), f.surface.Scale())
	}
	f.surface.StepFrame(0, 0)
}

// DispatchEvent delivers an input event to the flyout's child view.
func (f *MockFlyout) DispatchEvent(ev Event) {
	if f.dispatch != nil && !f.Closed {
		f.dispatch(toOSSurfaceEvent(ev))
	}
}

// AccessTree returns the flyout's current accessibility tree snapshot.
func (f *MockFlyout) AccessTree() *AccessTree {
	if f.surface == nil {
		return nil
	}
	return fromOSAccessTree(f.surface.AccessTree())
}
