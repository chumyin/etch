package ui_test

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestTextScaleEndToEndAndRichTextLiveRelayout(t *testing.T) {
	t.Parallel()
	var plainBounds, richBounds, childScopeBounds geom.RectF
	var seenScale float32
	var seenContrast bool
	tick := ui.NewState(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		seenScale = c.TextScale()
		seenContrast = c.HighContrast()
		ui.Col(c).Body(func() {
			ui.Text(c.KeyStr("plain"), "Hello World", text.Style{Size: 14}).
				OnLayout(func(b, _ geom.RectF) { plainBounds = b })
			ui.RichText(c.KeyStr("rich"),
				ui.TextSpan{Text: "Lead ", FontSize: 20},
				ui.TextSpan{Text: "Body", FontSize: 12},
			).OnLayout(func(b, _ geom.RectF) { richBounds = b })
			// Memoized child scope that does NOT read TextScale directly.
			ui.Scope(c, func(c *ui.Ctx) {
				_ = tick.Get(c)
				ui.Text(c.KeyStr("child"), "Scoped", text.Style{Size: 16}).
					OnLayout(func(b, _ geom.RectF) { childScopeBounds = b })
			})
		})
	}, uitest.TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if seenScale != 1 || seenContrast {
		t.Fatalf("initial TextScale=%v HighContrast=%v, want (1, false)", seenScale, seenContrast)
	}
	basePlainW, basePlainH := plainBounds.W, plainBounds.H
	baseRichH := richBounds.H
	baseChildH := childScopeBounds.H
	if basePlainW <= 0 || basePlainH <= 0 || baseRichH <= 0 || baseChildH <= 0 {
		t.Fatalf("expected non-zero baseline bounds: plain=%+v rich=%+v child=%+v",
			plainBounds, richBounds, childScopeBounds)
	}

	ts15 := 1.5
	hc := true
	tv.View.Surface().SetEnvOverride(engine.EnvOverride{
		TextScale:    &ts15,
		HighContrast: &hc,
	})
	tv.StepFrame(16 * time.Millisecond)

	if seenScale != 1.5 || !seenContrast {
		t.Fatalf("after override TextScale=%v HighContrast=%v, want (1.5, true)", seenScale, seenContrast)
	}
	if plainBounds.W <= float64(basePlainW)*1.2 || plainBounds.H <= float64(basePlainH)*1.2 {
		t.Fatalf("plain Text did not scale at 1.5x: base=(%.1fx%.1f) scaled=(%.1fx%.1f)",
			basePlainW, basePlainH, plainBounds.W, plainBounds.H)
	}
	if richBounds.H <= float64(baseRichH)*1.2 {
		t.Fatalf("RichText did not scale at 1.5x: baseH=%.1f scaledH=%.1f", baseRichH, richBounds.H)
	}
	if childScopeBounds.H <= float64(baseChildH)*1.2 {
		t.Fatalf("memoized child Scope Text did not re-layout at 1.5x: baseH=%.1f scaledH=%.1f",
			baseChildH, childScopeBounds.H)
	}

	// Clearing overrides returns to 1.0x and original bounds.
	tv.View.Surface().ClearEnvOverrides()
	tv.StepFrame(16 * time.Millisecond)
	if seenScale != 1 || seenContrast {
		t.Fatalf("after ClearEnvOverrides TextScale=%v HighContrast=%v, want (1, false)", seenScale, seenContrast)
	}
	if diff := plainBounds.W - basePlainW; diff < -0.5 || diff > 0.5 {
		t.Fatalf("after reset plainBounds.W=%.2f, want ~%.2f", plainBounds.W, basePlainW)
	}
}

func TestRespectTextScaleFalseOptOut(t *testing.T) {
	t.Parallel()
	respect := false
	var bounds geom.RectF
	var seenScale float32

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		seenScale = c.TextScale()
		ui.Text(c.KeyStr("fixed"), "Constant", text.Style{Size: 16}).
			OnLayout(func(b, _ geom.RectF) { bounds = b })
	}, uitest.TestViewOptions{
		Width:            300,
		Height:           120,
		Scale:            1,
		Backend:          "software",
		RespectTextScale: &respect,
	})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	baseW, baseH := bounds.W, bounds.H
	ts := 2.0
	tv.View.Surface().SetEnvOverride(engine.EnvOverride{TextScale: &ts})
	tv.StepFrame(16 * time.Millisecond)

	if seenScale != 1 {
		t.Fatalf("with RespectTextScale=false, c.TextScale() = %v, want 1", seenScale)
	}
	if bounds.W != baseW || bounds.H != baseH {
		t.Fatalf("RespectTextScale=false text changed size: (%v,%v) vs (%v,%v)",
			bounds.W, bounds.H, baseW, baseH)
	}
}
