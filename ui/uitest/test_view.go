package uitest

import (
	"context"
	"time"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/enginetest"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TestViewOptions configures an isolated virtual-clock L2 test/benchmark harness.
type TestViewOptions struct {
	Width              int
	Height             int
	Scale              float64
	RefreshHz          float64
	Backend            string
	Runtime            *engine.Runtime
	Probe              *probe.Recorder
	ReducedMotion      *bool
	RespectTextScale   *bool
	Context            context.Context
	DisableTasks       bool
	DisableDiagnostics bool
}

// TestView pairs a ui.View with a deterministic virtual-clock enginetest.Harness.
type TestView struct {
	View    *ui.View
	Harness *enginetest.Harness
	backend string
	rootFn  func(*ui.Ctx)
	opts    TestViewOptions
}

// NewTestView constructs an isolated virtual-clock L2 TestView.
func NewTestView(root func(*ui.Ctx), opts TestViewOptions) (*TestView, error) {
	var h *enginetest.Harness
	v, err := ui.BindSurface(root, ui.ViewOptions{
		ReducedMotion:    opts.ReducedMotion,
		RespectTextScale: opts.RespectTextScale,
		Context:          opts.Context,
		DisableTasks:     opts.DisableTasks,
	}, func(cb engine.Callbacks) (*engine.Runtime, *engine.Surface, error) {
		var herr error
		h, herr = enginetest.NewHarness(enginetest.HarnessOptions{
			Width:     opts.Width,
			Height:    opts.Height,
			Scale:     opts.Scale,
			RefreshHz: opts.RefreshHz,
			Backend:   opts.Backend,
			Runtime:   opts.Runtime,
			Probe:     opts.Probe,
			Callbacks: cb,
		})
		if herr != nil {
			return nil, nil, herr
		}
		return h.Runtime, h.Surface, nil
	})
	if err != nil {
		return nil, err
	}
	if !opts.DisableDiagnostics {
		v.Dev().SetDiagnostics(true)
	}
	return &TestView{
		View:    v,
		Harness: h,
		backend: opts.Backend,
		rootFn:  root,
		opts:    opts,
	}, nil
}

func (tv *TestView) StepFrame(dt time.Duration) bool { return tv.Harness.StepFrame(dt) }
func (tv *TestView) Advance(dt time.Duration) time.Duration {
	return tv.Harness.Advance(dt)
}
func (tv *TestView) Resize(w, h int, scale float64) { tv.Harness.Resize(w, h, scale) }
func (tv *TestView) SetEnv(env input.Env, mask input.EnvMask) {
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
func (tv *TestView) SendEvent(ev input.SurfaceEvent) input.EventOutcome {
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
		return tv.View.Dev().AuditParity(maxDelta)
	}
	sc := float64(tv.View.Surface().Scale())
	if sc <= 0 {
		sc = 1
	}
	dipW := max(int(float64(w)/sc+0.5), 1)
	dipH := max(int(float64(hPx)/sc+0.5), 1)
	fresh, err := NewTestView(tv.rootFn, TestViewOptions{
		Width:              dipW,
		Height:             dipH,
		Scale:              sc,
		RefreshHz:          tv.opts.RefreshHz,
		Backend:            tv.backend,
		ReducedMotion:      tv.opts.ReducedMotion,
		RespectTextScale:   tv.opts.RespectTextScale,
		DisableTasks:       true,
		DisableDiagnostics: true,
	})
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.View.Surface().SetEnv(tv.View.Surface().Env(), input.EnvAll)
	fresh.StepFrame(0)
	_, _, want := fresh.Readback()
	return engine.ComparePixels("ui-incremental-vs-full", got, want, w, hPx, maxDelta)
}
