package ui_test

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestColorWithAlpha(t *testing.T) {
	t.Parallel()
	base := ui.Hex(0x804020)
	half := base.WithAlpha(0.5)
	if math.Abs(float64(half.A-0.5)) > 1e-5 ||
		math.Abs(float64(half.R-(float32(0x80)/255.0)*0.5)) > 1e-5 ||
		math.Abs(float64(half.G-(float32(0x40)/255.0)*0.5)) > 1e-5 ||
		math.Abs(float64(half.B-(float32(0x20)/255.0)*0.5)) > 1e-5 {
		t.Fatalf("unexpected half-alpha color: %+v", half)
	}

	translucent := ui.RGBA(0.8, 0.4, 0.2, 0.25)
	replaced := translucent.WithAlpha(0.75)
	want := ui.RGBA(0.8, 0.4, 0.2, 0.75)
	if math.Abs(float64(replaced.R-want.R)) > 1e-5 ||
		math.Abs(float64(replaced.G-want.G)) > 1e-5 ||
		math.Abs(float64(replaced.B-want.B)) > 1e-5 ||
		math.Abs(float64(replaced.A-want.A)) > 1e-5 {
		t.Fatalf("WithAlpha on translucent color = %+v, want %+v", replaced, want)
	}

	if got := base.WithAlpha(-0.5); got != (ui.Color{}) {
		t.Fatalf("negative WithAlpha = %+v, want zero Color", got)
	}
	if got := (ui.Color{}).WithAlpha(0.8); got != (ui.Color{}) {
		t.Fatalf("transparent.WithAlpha = %+v, want zero Color", got)
	}
	if got := translucent.WithAlpha(2.0); math.Abs(float64(got.A-1.0)) > 1e-5 {
		t.Fatalf("WithAlpha(>1) alpha = %v, want 1", got.A)
	}
}

func TestStateSetNoopSkipsRebuildAndAlloc(t *testing.T) {
	bSt := ui.NewState(true)
	iSt := ui.NewState(42)
	fSt := ui.NewState(float32(0.5))
	sSt := ui.NewState("hello")
	cSt := ui.NewState(ui.Hex(0x112233))

	builds := 0
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Row(c).Size(ui.Fill, ui.Fill).Bg(ui.StateColor(c, cSt)).Opacity(ui.StateFloat(c, fSt)).Body(func() {
			_ = bSt.Get(c)
			_ = iSt.Get(c)
			ui.TextState(c, sSt, text.Style{Size: 14})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 80})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}

	bSt.Set(true)
	iSt.Set(42)
	fSt.Set(0.5)
	sSt.Set("hello")
	cSt.Set(ui.Hex(0x112233))
	tv.StepFrame(16 * time.Millisecond)
	if builds != 1 {
		t.Fatalf("builds after equal Set calls = %d, want 1", builds)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		iSt.Set(42)
		sSt.Set("hello")
		cSt.Set(ui.Hex(0x112233))
		bSt.Set(true)
		fSt.Set(0.5)
	}); allocs != 0 {
		t.Fatalf("equal State.Set allocs = %v, want 0", allocs)
	}

	sSt.Touch()
	tv.StepFrame(16 * time.Millisecond)

	iSt.Set(43)
	tv.StepFrame(16 * time.Millisecond)
	if builds != 2 {
		t.Fatalf("builds after distinct Set = %d, want 2", builds)
	}
}

func TestParentStateSetRebuildsMemoizedChildInSameFrame(t *testing.T) {
	t.Parallel()
	parentVal := ui.NewState(0)
	childSnap := ui.NewState(0)
	rendered := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		v := parentVal.Get(c)
		if childSnap.Peek() != v {
			childSnap.Set(v)
		}
		ui.ScopeWhen(c.KeyStr("memo-child"), false, func(c *ui.Ctx) {
			cur := childSnap.Get(c)
			rendered = cur
			ui.Box(c).Size(ui.Px(40), ui.Px(20))
		})
	}, uitest.TestViewOptions{Width: 160, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if rendered != 0 {
		t.Fatalf("initial rendered = %d, want 0", rendered)
	}

	parentVal.Set(7)
	tv.StepFrame(16 * time.Millisecond)
	if rendered != 7 {
		t.Fatalf("same-frame rendered after parent State.Set = %d, want 7", rendered)
	}
	tv.StepFrame(16 * time.Millisecond)
	if tv.FramePending() {
		t.Fatal("FramePending() = true after idle frame, want false")
	}
}
