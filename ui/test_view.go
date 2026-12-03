package ui

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe"
)

// TestViewOptions configures an isolated virtual-clock L2 test/benchmark harness.
type TestViewOptions struct {
	Width         int
	Height        int
	Scale         float64
	RefreshHz     float64
	Backend       string
	Runtime       *engine.Runtime
	Probe         *probe.Recorder
	ReducedMotion *bool
}

// TestView pairs a ui.View with a deterministic virtual-clock rt/engine.Harness.
type TestView struct {
	View    *View
	Harness *engine.Harness
	backend string
	opts    TestViewOptions
}

// NewTestView constructs an isolated virtual-clock L2 TestView.
func NewTestView(root func(*Ctx), opts TestViewOptions) (*TestView, error) {
	v := newViewCore(opts.Runtime, root, ViewOptions{
		ReducedMotion: opts.ReducedMotion,
	})
	h, err := engine.NewHarness(engine.HarnessOptions{
		Width:     opts.Width,
		Height:    opts.Height,
		Scale:     opts.Scale,
		RefreshHz: opts.RefreshHz,
		Backend:   opts.Backend,
		Runtime:   opts.Runtime,
		Probe:     opts.Probe,
		Callbacks: v.surfaceCallbacks(),
	})
	if err != nil {
		return nil, err
	}
	v.rt = h.Runtime
	v.surf = h.Surface
	v.hitOwner = v.surf.AllocHitOwner()
	if r := v.surf.Router(); r != nil {
		r.SetPolicy(hit.RouterPolicy{NoAutoFocusClear: true})
	}
	if opts.ReducedMotion != nil && v.surf.Motion() != nil {
		v.surf.Motion().SetReducedMotion(*opts.ReducedMotion)
	}
	v.surf.MarkDirty(geom.DirtyTree)
	return &TestView{
		View:    v,
		Harness: h,
		backend: opts.Backend,
		opts:    opts,
	}, nil
}

func (tv *TestView) StepFrame(dt time.Duration) bool { return tv.Harness.StepFrame(dt) }
func (tv *TestView) Advance(dt time.Duration) time.Duration {
	return tv.Harness.Advance(dt)
}
func (tv *TestView) Resize(w, h int, scale float64) { tv.Harness.Resize(w, h, scale) }
func (tv *TestView) SetEnv(env geom.Env, mask geom.EnvMask) {
	tv.Harness.Surface.SetEnv(env, mask)
}
func (tv *TestView) Settle(maxFrames int) int {
	if maxFrames <= 0 {
		maxFrames = 180
	}
	frames := 0
	for frames < maxFrames {
		tv.StepFrame(16 * time.Millisecond)
		frames++
		mot := tv.Harness.Surface.Motion()
		tbl := tv.Harness.Surface.Bindings()
		pendingScopes := tbl != nil && tbl.Scopes.Count() > 0
		if mot.ActiveCount() == 0 && mot.PendingSettleCount() == 0 && !pendingScopes {
			break
		}
	}
	return frames
}
func (tv *TestView) SendEvent(ev geom.SurfaceEvent) geom.EventOutcome {
	return tv.Harness.SendEvent(ev)
}
func (tv *TestView) Readback() (w, h int, rgba []byte) { return tv.Harness.Readback() }

func (tv *TestView) Close() {
	if tv == nil {
		return
	}
	if tv.View != nil {
		tv.View.Detach()
	}
	if tv.Harness != nil {
		tv.Harness.Close()
	}
}

// AuditParity renders a fresh full rebuild from scratch at current state and compares
// pixel output against tv's incremental state.
func (tv *TestView) AuditParity(maxDelta int) error {
	w, hPx, got := tv.Readback()
	if w <= 0 || hPx <= 0 || len(got) == 0 {
		return tv.View.AuditParity(maxDelta)
	}
	sc := float64(tv.View.surf.Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := max(int(float64(w)/sc+0.5), 1)
	dipH := max(int(float64(hPx)/sc+0.5), 1)
	fresh, err := NewTestView(tv.View.rootFn, TestViewOptions{
		Width:         dipW,
		Height:        dipH,
		Scale:         sc,
		RefreshHz:     tv.opts.RefreshHz,
		Backend:       tv.backend,
		ReducedMotion: tv.View.opts.ReducedMotion,
	})
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.View.surf.SetEnv(tv.View.surf.Env(), geom.EnvAll)
	fresh.StepFrame(0)
	_, _, want := fresh.Readback()
	return engine.ComparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}

// AuditParity builds a fresh offscreen View from scratch with the same root, viewport,
// scale, and backend, and verifies pixel parity against v's incremental frame.
func (v *View) AuditParity(maxDelta int) error {
	if v == nil || v.surf == nil {
		return nil
	}
	w, hPx, got := v.surf.Capture()
	sc := float64(v.surf.Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := float64(max(w, 1)) / sc
	dipH := float64(max(hPx, 1)) / sc
	bk := ""
	if v.rt != nil {
		bk = v.rt.Backend
	}
	freshRT := engine.NewRuntime(engine.RuntimeOptions{Backend: bk})
	defer freshRT.Close()
	freshView := NewView(freshRT, v.rootFn, v.opts)
	defer freshView.Detach()
	freshView.surf.AttachTarget(engine.SurfaceTarget{
		InitialWidth:  dipW,
		InitialHeight: dipH,
		InitialScale:  float32(sc),
		InitialEnv:    v.surf.Env(),
	})
	freshView.surf.MarkDirty(geom.DirtyTree)
	freshView.surf.StepFrame(geom.SurfaceEvent{Timestamp: 16 * time.Millisecond})
	_, _, want := freshView.surf.Capture()
	return engine.ComparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}
