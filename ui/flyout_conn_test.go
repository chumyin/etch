package ui_test

import (
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/uibridge"
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/ui"
)

type fakeConnFlyout struct {
	spec       content.FlyoutSpec
	ct         content.Content
	conn       *content.Conn
	shown      bool
	showFocus  bool
	focused    int
	invalCount int
	closed     bool
	onClose    []func()
	anchor     [4]float64
}

func (f *fakeConnFlyout) Show(focus bool) {
	if f.conn != nil && f.conn.Fit != nil {
		f.conn.Fit()
	}
	f.shown = true
	f.showFocus = focus
}
func (f *fakeConnFlyout) Focus()                 { f.focused++ }
func (f *fakeConnFlyout) SetAnchor(a [4]float64) { f.anchor = a }
func (f *fakeConnFlyout) Invalidate() {
	f.invalCount++
	if f.conn != nil && f.conn.Changed != nil {
		f.conn.Changed()
	}
}
func (f *fakeConnFlyout) Close() {
	if f.closed {
		return
	}
	f.closed = true
	for _, fn := range f.onClose {
		fn()
	}
}
func (f *fakeConnFlyout) OnClose(fn func()) {
	f.onClose = append(f.onClose, fn)
}

func TestViewFlyoutConnFitEscapeMaterialAndLifecycle(t *testing.T) {
	t.Parallel()
	var childFlyout *fakeConnFlyout
	var fitW, fitH float64
	fitReports := 0
	escaped := 0

	parentSurf := rt.NewSurface(software.NewRenderer(320, 240, 1), 320, 240, 1)
	parentConn := &content.Conn{
		Env: content.Env{Scale: 1},
		Flyout: func(spec content.FlyoutSpec, ct content.Content) content.Flyout {
			fl := &fakeConnFlyout{spec: spec, ct: ct, anchor: spec.Anchor}
			fl.conn = &content.Conn{
				Env:      content.Env{Scale: 1, ShowsMaterial: spec.Material},
				FitWidth: func() (float64, float64) { return 100, 400 },
				ContentSize: func(w, h float64) {
					fitW, fitH = w, h
					fitReports++
				},
				Escape: func() { escaped++ },
			}
			ct.AttachContent(fl.conn)
			childFlyout = fl
			return fl
		},
	}

	var opened ui.FlyoutHandle
	var childHasMaterial bool
	var childBuilds int
	boxH := ui.NewState(float32(96))
	var parentView *ui.View
	parentView = uibridge.NewView(parentSurf, func(c *ui.Ctx) {
		if opened == nil {
			opened = c.OpenFlyout(ui.FlyoutSpec{
				Anchor:    geom.RectF{X: 20, Y: 30, W: 80, H: 24},
				Placement: "bottom-start",
				Material:  true,
				Radius:    10,
				FadeIn:    true,
			}, func(fc *ui.Ctx) {
				childBuilds++
				childHasMaterial = fc.Env().ShowsMaterial
				ui.Box(fc).Size(ui.Px(180), ui.Px(boxH.Get(fc))).Bg(ui.RGBA(0.2, 0.2, 0.2, 0.85))
			})
		}
	}, ui.ViewOptions{DisableTasks: true, DisableDevControl: true}).(*ui.View)
	defer parentView.Detach()

	uibridge.Surface(parentView).AttachContent(parentConn)

	if opened == nil || childFlyout == nil {
		t.Fatal("expected OpenFlyout to return a non-nil handle wired through Conn.Flyout")
	}
	if !childHasMaterial {
		t.Fatal("expected child flyout Env().ShowsMaterial == true")
	}
	if fitReports == 0 || fitW != 180 || fitH != 96 {
		t.Fatalf("initial fit report = (%.1f, %.1f) count=%d, want (180, 96)", fitW, fitH, fitReports)
	}

	// Show triggers Conn.Fit before displaying.
	opened.Show(true)
	if !childFlyout.shown || !childFlyout.showFocus {
		t.Fatalf("expected Show(true) recorded, got shown=%v focus=%v", childFlyout.shown, childFlyout.showFocus)
	}

	// Verify transparent clear when ShowsMaterial is active.
	childSurf := childFlyout.ct.(*rt.Surface)
	if childSurf.WorkScene().ClearColor != ([4]float32{}) {
		t.Fatalf("vibrancy flyout ClearColor = %v, want transparent zero", childSurf.WorkScene().ClearColor)
	}

	// Dynamic content height change reports new ContentSize on rebuild.
	boxH.Set(144)
	opened.Invalidate()
	if childFlyout.conn.Fit == nil || !childFlyout.conn.Fit() {
		t.Fatal("expected Conn.Fit() to rebuild and report true")
	}
	if fitW != 180 || fitH != 144 {
		t.Fatalf("updated fit report = (%.1f, %.1f), want (180, 144)", fitW, fitH)
	}

	// Unhandled Escape forwards to Conn.Escape.
	out := childFlyout.conn.Event(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	if out != input.OutcomeHandled || escaped != 1 {
		t.Fatalf("Escape outcome=%v escaped=%d, want Handled & 1", out, escaped)
	}

	// EnvVibrancy change triggers reactive rebuild.
	before := childBuilds
	childFlyout.conn.Env.ShowsMaterial = false
	childFlyout.conn.EnvChanged(childFlyout.conn.Env, content.EnvVibrancy)
	childFlyout.conn.Fit()
	if childBuilds <= before || childHasMaterial {
		t.Fatalf("expected EnvVibrancy change to rebuild child (builds %d -> %d, material=%v)", before, childBuilds, childHasMaterial)
	}

	// Closing detaches child view cleanly.
	opened.Close()
	if !childFlyout.closed {
		t.Fatal("expected Close to close underlying content.Flyout")
	}
}
