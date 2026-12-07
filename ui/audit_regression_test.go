package ui_test

import (
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func mustTestView(t *testing.T, w, h int, opts uitest.TestViewOptions, root func(*ui.Ctx)) *uitest.TestView {
	t.Helper()
	if opts.Width == 0 {
		opts.Width = w
	}
	if opts.Height == 0 {
		opts.Height = h
	}
	if opts.Scale == 0 {
		opts.Scale = 1
	}
	if opts.Backend == "" {
		opts.Backend = "software"
	}
	tv, err := uitest.NewTestView(root, opts)
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	t.Cleanup(tv.Close)
	return tv
}

func pxAt(tv *uitest.TestView, x, y int) [4]byte {
	w, h, rgba := tv.Readback()
	if x < 0 || y < 0 || x >= w || y >= h || len(rgba) < (y*w+x)*4+4 {
		return [4]byte{}
	}
	i := (y*w + x) * 4
	return [4]byte{rgba[i], rgba[i+1], rgba[i+2], rgba[i+3]}
}

func anyPixelChanged(tv *uitest.TestView, x0, y0, x1, y1 int, bg [4]byte) bool {
	w, h, rgba := tv.Readback()
	x0 = max(x0, 0)
	y0 = max(y0, 0)
	x1 = min(x1, w)
	y1 = min(y1, h)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*w + x) * 4
			if rgba[i] != bg[0] || rgba[i+1] != bg[1] || rgba[i+2] != bg[2] || rgba[i+3] != bg[3] {
				return true
			}
		}
	}
	return false
}

func TestAuditStaticAndReactiveLayerTransforms(t *testing.T) {
	t.Parallel()
	rx := ui.NewState(float32(0))
	ry := ui.NewState(float32(0))
	sy := ui.NewState(float32(1))
	op := ui.NewState(float32(1))
	zeroScale := ui.NewState(false)
	use3D := ui.NewState(true)

	tv := mustTestView(t, 120, 100, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x000000)).Body(func() {
			// 1. Static ScaleXY (distinguishes Y scale from X) + TranslateY.
			ui.Box(c.KeyStr("static")).Pos(10, 10).Size(ui.Fixed(10), ui.Fixed(10)).
				ScaleXY(ui.F(1), ui.F(3)).TranslateY(ui.F(10)).Bg(ui.Hex(0x00ff00))

			// 2. Reactive Translate + ScaleXY + Opacity via StateFloat.
			h := ui.Box(c.KeyStr("react")).Pos(40, 10).Size(ui.Fixed(10), ui.Fixed(10)).
				Translate(ui.StateFloat(c, rx), ui.StateFloat(c, ry)).
				ScaleXY(ui.F(1), ui.StateFloat(c, sy)).
				Opacity(ui.StateFloat(c, op)).
				Bg(ui.Hex(0xff0000))
			if zeroScale.Get(c) {
				h.Scale(ui.F(0))
			}

			// 3. Transform3D clear when toggled off incrementally.
			h3d := ui.Box(c.KeyStr("m3d")).Pos(80, 10).Size(ui.Fixed(20), ui.Fixed(20)).
				Bg(ui.Hex(0x0000ff))
			if use3D.Get(c) {
				h3d.Transform3D([16]float32{
					1, 0, 0, 0,
					0, 1, 0, 0,
					0, 0, 1, 0,
					0, 20, 0, 1,
				})
			}
		})
	})
	tv.StepFrame(0)

	// Static ScaleXY(1, 3) + TranslateY(10) on (10,10,10x10) paints at y=[20..50), x=[10..20).
	if got := pxAt(tv, 15, 45); got[1] < 240 {
		t.Fatalf("static ScaleXY Y-axis missed (15,45): got %v", got)
	}
	if got := pxAt(tv, 25, 45); got[1] > 10 {
		t.Fatalf("static ScaleXY X-axis unexpectedly scaled to (25,45): got %v", got)
	}
	// Transform3D translates (80,10,20x20) down by +20 on frame 0.
	if got := pxAt(tv, 90, 40); got[2] < 240 {
		t.Fatalf("Transform3D missed (90,40): got %v", got)
	}

	// Reactive updates without Go rebuilds.
	rx.Set(10)
	ry.Set(15)
	sy.Set(2)
	op.Set(0.5)
	tv.StepFrame(16 * time.Millisecond)
	// New position (50, 25) with height 20 -> (55, 40) should be red ~128.
	if got := pxAt(tv, 55, 40); got[0] < 100 || got[0] > 160 {
		t.Fatalf("reactive Translate+ScaleXY+Opacity at (55,40): got %v", got)
	}

	// Clearing Transform3D must return box to (80,10..30).
	use3D.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 90, 15); got[2] < 240 {
		t.Fatalf("after ClearTransform3D expected box at (90,15), got %v", got)
	}
	if got := pxAt(tv, 90, 40); got[2] > 10 {
		t.Fatalf("stale Transform3D still active at (90,40): got %v", got)
	}

	// Explicit Scale(0) must hide node rather than defaulting to identity scale 1.
	zeroScale.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 45, 15); got[0] > 10 {
		t.Fatalf("Scale(0) rendered visible pixel at (45,15): got %v", got)
	}
}

func TestAuditSettledSpringPersistsAcrossSiblingRebuild(t *testing.T) {
	t.Parallel()
	trigger := ui.NewState(false)
	label := ui.NewState("before")

	tv := mustTestView(t, 120, 60, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x000000)).Body(func() {
			target := float32(0)
			if trigger.Get(c) {
				target = 60
			}
			sp := ui.Spring(c, target, ui.SpringSnappy)
			ui.Box(c.KeyStr("mover")).Pos(10, 10).Size(ui.Fixed(20), ui.Fixed(20)).
				TranslateX(sp).Bg(ui.Hex(0x00ff00))
			ui.Box(c.KeyStr("sib")).Pos(10, 40).Size(ui.Fixed(40), ui.Fixed(12)).Body(func() {
				ui.Text(c, label.Get(c), text.Style{Size: 10}).Fg(ui.Hex(0xffffff))
			})
		})
	})
	tv.StepFrame(0)

	trigger.Set(true)
	frames := tv.Settle(180)
	if frames <= 1 {
		t.Fatalf("expected spring settling frames > 1, got %d", frames)
	}
	if got := pxAt(tv, 80, 20); got[1] < 240 {
		t.Fatalf("settled spring did not reach x=80 (px=%v)", got)
	}

	// Trigger sibling rebuild while mover's spring target hasn't changed.
	label.Set("after")
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 80, 20); got[1] < 240 {
		t.Fatalf("settled spring jumped back on unrelated rebuild: px=%v", got)
	}
	if got := pxAt(tv, 15, 20); got[1] > 10 {
		t.Fatalf("mover unexpectedly present at origin (15,20): px=%v", got)
	}
}

func TestAuditConcurrentStateChurnAndABASafety(t *testing.T) {
	t.Parallel()
	show := ui.NewState(true)
	col := ui.NewState(ui.Hex(0x11aa22))
	sc := ui.NewState(float32(1))
	txt := ui.NewState("init")

	tv := mustTestView(t, 160, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x000000)).Body(func() {
			if show.Get(c) {
				ui.Box(c.KeyStr("a")).Pos(10, 10).Size(ui.Fixed(30), ui.Fixed(20)).
					Bg(ui.StateColor(c, col)).Opacity(ui.StateFloat(c, sc))
				ui.Box(c.KeyStr("b")).Pos(50, 10).Size(ui.Fixed(60), ui.Fixed(20)).Body(func() {
					ui.TextState(c, txt, text.Style{Size: 12}).Fg(ui.Hex(0xffffff))
				})
			}
		})
	})
	tv.StepFrame(0)

	// Hammer leaf States concurrently from multiple goroutines while toggling mount (slot reuse).
	var stop atomic.Bool
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; !stop.Load() && i < 200; i++ {
				if (i+id)&1 == 0 {
					col.Set(ui.Hex(0x22cc44))
					sc.Set(0.75)
					txt.Set("ping")
				} else {
					col.Set(ui.Hex(0xcc4422))
					sc.Set(0.9)
					txt.Set("pong")
				}
			}
		}(g)
	}
	for i := range 20 {
		show.Set(i%2 == 0)
		tv.StepFrame(16 * time.Millisecond)
	}
	stop.Store(true)
	wg.Wait()
	tv.StepFrame(16 * time.Millisecond)
}

func TestAuditReconcileKeysMixedKindsAndTextColorReset(t *testing.T) {
	t.Parallel()
	flip := ui.NewState(false)
	tv := mustTestView(t, 160, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Row(c).Size(ui.Fill, ui.Fill).PadAll(4).Gap(4).Bg(ui.Hex(0x101010)).Body(func() {
			// Mixed kind under the same explicit key ("morph"): Box <-> Text.
			if !flip.Get(c) {
				ui.Box(c.KeyStr("morph")).Size(ui.Fixed(40), ui.Fixed(20)).Bg(ui.Hex(0x224488))
			} else {
				ui.Text(c.KeyStr("morph"), "OK", text.Style{Size: 14}).Fg(ui.Hex(0xffffff))
			}
			// Explicit typed key collision safety (string "1" vs int 1).
			ui.Box(c.KeyStr("1")).Size(ui.Fixed(12), ui.Fixed(12)).Bg(ui.Hex(0xff0000))
			ui.Box(c.KeyInt(1)).Size(ui.Fixed(12), ui.Fixed(12)).Bg(ui.Hex(0x00ff00))

			// Same-ordinal reused Text with Fg toggling off must reset coldText.color to default.
			th := ui.Text(c, "X", text.Style{Size: 16})
			if !flip.Get(c) {
				th.Fg(ui.Hex(0x00ff00))
			} else {
				th.Fg(ui.Hex(0xff0000))
			}
		})
	})
	tv.StepFrame(0)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("initial AuditParity: %v", err)
	}
	flip.Set(true)
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("flipped AuditParity: %v", err)
	}
}

type uncomparableSliceKey []int

var ctxSliceKey = ui.NewContext([]int(nil))
var ctxFuncKey = ui.NewContext((func() int)(nil))

func TestAuditNonComparableContextRootAndChildScopes(t *testing.T) {
	t.Parallel()
	items := ui.NewState([]int{1, 2})
	mult := ui.NewState(2)
	rootTick := ui.NewState(0)
	childTick := ui.NewState(0)

	var order []string
	var condCalls atomic.Int32
	condRead := ui.NewState(true)
	condVal := ui.NewState(10)

	tv := mustTestView(t, 120, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		_ = rootTick.Get(c)
		order = append(order, "root")
		m := mult.Get(c)
		ui.Provide(c, ctxSliceKey, items.Get(c), func() {
			ui.Provide(c, ctxFuncKey, func() int { return m }, func() {
				ui.Col(c).Fill().Body(func() {
					ui.Scope(c, func(c *ui.Ctx) {
						_ = childTick.Get(c)
						fn := ui.Read(c, ctxFuncKey)
						sl := ui.Read(c, ctxSliceKey)
						order = append(order, "child")
						ui.Box(c).Size(ui.Fixed(float32(len(sl)*10+fn())), ui.Fixed(10)).Bg(ui.Hex(0x4488cc))
					})
				})
			})
		})
		ui.Scope(c, func(c *ui.Ctx) {
			condCalls.Add(1)
			v := 0
			if condRead.Get(c) {
				v = condVal.Get(c)
			}
			ui.Box(c).Size(ui.Fixed(float32(10+v)), ui.Fixed(10)).Bg(ui.Hex(0x228844))
		})
	})
	tv.StepFrame(0)
	order = order[:0]

	// Dirty BOTH root and child in the same frame; root runs before child without skipping child.
	rootTick.Set(1)
	childTick.Set(1)
	items.Set([]int{1, 2, 3})
	mult.Set(5)
	tv.StepFrame(16 * time.Millisecond)
	if len(order) < 2 || order[0] != "root" || order[1] != "child" {
		t.Fatalf("unexpected rebuild order for root+child dirty in same frame: %v", order)
	}

	// While condRead is true, condVal is subscribed.
	beforeCond := condCalls.Load()
	condVal.Set(11)
	tv.StepFrame(16 * time.Millisecond)
	if got := condCalls.Load(); got != beforeCond+1 {
		t.Fatalf("expected cond to rebuild while subscribed: condCalls %d -> %d", beforeCond, got)
	}

	// Flip condRead to false so condVal is no longer read -> must unsubscribe.
	condRead.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	afterStop := condCalls.Load()

	condVal.Set(99)
	tv.StepFrame(16 * time.Millisecond)
	if got := condCalls.Load(); got != afterStop {
		t.Fatalf("conditional State.Get did not unsubscribe: condCalls %d -> %d", afterStop, got)
	}
	_ = uncomparableSliceKey(nil)
}

func TestAuditColorCompositionFluentOrderAndBindings(t *testing.T) {
	t.Parallel()
	base := ui.NewState(ui.Hex(0xff0000))
	mix := ui.NewState(ui.Hex(0x0000ff))
	tSt := ui.NewState(float32(0.5))
	aSt := ui.NewState(float32(1.0))

	tv := mustTestView(t, 160, 80, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x000000)).Body(func() {
			// .Bg before .Squircle + .Border
			ui.Box(c.KeyStr("sq")).Pos(4, 4).Size(ui.Fixed(30), ui.Fixed(30)).
				Bg(ui.Hex(0x00ff00)).Radius(6).CornerStyle(ui.CornerContinuous).
				Border(ui.Border{Width: 2, Color: ui.Hex(0xffffff)})

			// Alpha(StateColor, Const(0.5))
			ui.Box(c.KeyStr("al")).Pos(40, 4).Size(ui.Fixed(30), ui.Fixed(30)).
				Bg(ui.Alpha(c, ui.StateColor(c, base), ui.F(0.5)))

			// Nested MixIn + Lerp + Alpha
			nested := ui.Alpha(c,
				ui.MixIn(c, ui.MixOklab, ui.StateColor(c, base), ui.StateColor(c, mix), ui.Lerp(c, 0, 1, ui.StateFloat(c, tSt))),
				ui.Lerp(c, 0.2, 1.0, ui.StateFloat(c, aSt)),
			)
			ui.Box(c.KeyStr("nest")).Pos(80, 4).Size(ui.Fixed(30), ui.Fixed(30)).Bg(nested)
		})
	})
	tv.StepFrame(0)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("initial AuditParity: %v", err)
	}

	if got := pxAt(tv, 55, 19); got[0] < 100 || got[0] > 160 {
		t.Fatalf("Alpha(StateColor, 0.5) unexpected pixel %v", got)
	}
	base.Set(ui.Hex(0x00ff00))
	tSt.Set(1.0)
	aSt.Set(0.5)
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("mutated color composition AuditParity: %v", err)
	}
}

func TestAuditShadowsLayersZOrderAndTextPaint(t *testing.T) {
	t.Parallel()
	layered := ui.NewState(true)
	msg := ui.NewState("hi")

	tv := mustTestView(t, 200, 120, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		ui.Box(c).Fill().Bg(ui.Hex(0x181820)).Body(func() {
			// ZStack + explicit ZOrder sibling break.
			ui.ZStack(c).Pos(8, 8).Size(ui.Fixed(40), ui.Fixed(40)).Body(func() {
				ui.Box(c.KeyStr("top")).ZOrder(5).Size(ui.Fixed(30), ui.Fixed(30)).Bg(ui.Hex(0xff0000))
				ui.Box(c.KeyStr("bot")).ZOrder(1).Size(ui.Fixed(30), ui.Fixed(30)).Bg(ui.Hex(0x00ff00))
			})

			// Layered container ZOrder>=2 keeps its own Bg below higher-ZOrder children,
			// AND keeps outer shadow visible outside clip bounds!
			outer := ui.Box(c.KeyStr("clipShadow")).Pos(60, 16).Size(ui.Fixed(36), ui.Fixed(36)).
				Clip(ui.ClipRounded).Radius(6).ZOrder(2).
				Bg(ui.Hex(0x2244aa)).
				Shadow(ui.Shadow{Blur: 8, OffsetY: 4, Color: ui.HexA(0xffffffaa)})
			if !layered.Get(c) {
				outer.Clip(ui.ClipNone).ZOrder(0)
			}
			outer.Body(func() {
				ui.Box(c.KeyStr("child")).Pos(6, 6).ZOrder(3).Size(ui.Fixed(16), ui.Fixed(16)).Bg(ui.Hex(0xffff00))
			})

			// Inset shadow persists across rebuilds.
			ui.Box(c.KeyStr("inset")).Pos(116, 16).Size(ui.Fixed(36), ui.Fixed(36)).
				Radius(6).Bg(ui.Hex(0x88aacc)).
				Shadow(ui.Shadow{Blur: 6, Inset: true, OffsetY: 2, Color: ui.HexA(0x000000aa)})

			// Unlayered Text with .Bg + .Border + dynamic TextState growth reflow.
			ui.Box(c.KeyStr("txtbox")).Pos(10, 68).Size(ui.Fixed(80), ui.Hug).Body(func() {
				ui.TextState(c, msg, text.Style{Size: 12}).
					Fg(ui.Hex(0xffffff)).
					Bg(ui.Hex(0x334455)).
					Border(ui.Border{Width: 1, Color: ui.Hex(0xffaa00)})
			})
		})
	})
	tv.StepFrame(0)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("initial AuditParity: %v", err)
	}
	// ZStack top (ZOrder 5) wins over bot (ZOrder 1).
	if got := pxAt(tv, 20, 20); got[0] < 240 || got[1] > 10 {
		t.Fatalf("ZStack ZOrder broken at (20,20): got %v", got)
	}
	// Container ZOrder 2 child (ZOrder 3) must remain visible above container Bg.
	if got := pxAt(tv, 70, 26); got[0] < 240 || got[1] < 240 {
		t.Fatalf("layered ZOrder=2 container Bg hid child at (70,26): got %v", got)
	}
	// Clipped outer shadow must remain visible below box bottom (y=52..60).
	bgPx := pxAt(tv, 5, 5)
	if !anyPixelChanged(tv, 64, 53, 92, 60, bgPx) {
		t.Fatal("clipped outer shadow missing outside ClipRounded bounds")
	}

	// Unlayer container and verify zero Layer/Chunk leaks + expand multiline TextState.
	layered.Set(false)
	msg.Set("hello world wraps onto multiple lines cleanly")
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("post-unlayer + text growth AuditParity: %v", err)
	}
	if sc := tv.Harness.Surface.Scene(); sc.Layers().LiveCount() > 1 {
		t.Fatalf("expected unlayered container to free its GPU Layer; LiveCount=%d", sc.Layers().LiveCount())
	}
}

func TestAuditLayoutBasicStyleFluentAndTestViewHelpers(t *testing.T) {
	t.Parallel()
	rm := true
	card := ui.Style{}.Radius(6).Bg(ui.Hex(0x223344)).Merge(ui.Style{}.Bg(ui.Hex(0x336699)))

	tv := mustTestView(t, 160, 80, uitest.TestViewOptions{ReducedMotion: &rm}, func(c *ui.Ctx) {
		// Scope wrapping Fill child inside Col, plus empty Hug container and MainAlign center.
		ui.Col(c).Fill().Align(ui.AlignCenter, ui.AlignCenter).Bg(ui.Hex(0x111111)).Body(func() {
			ui.Box(c).Size(ui.Hug, ui.Hug).PadAll(4).Bg(ui.Hex(0x444444))
			ui.Scope(c, func(c *ui.Ctx) {
				ui.Box(c).W(ui.Px(40)).H(ui.Pct(0.5)).Apply(card)
			})
			// Ensure Spring respects SetReducedMotion via SetEnv/ViewOptions.
			sp := ui.SpringFrom(c, 0, 20, ui.SpringSnappy)
			ui.Box(c).Size(ui.Fixed(10), ui.Fixed(10)).TranslateX(sp).Bg(ui.Hex(0x00ff00))
		})
	})
	tv.StepFrame(0)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
	tv.SetEnv(input.Env{Dark: true, Preferences: input.Preferences{ReduceMotion: true}}, input.EnvDark|input.EnvPreferences)
	tv.StepFrame(16 * time.Millisecond)
	if active := tv.Harness.Surface.Motion().ActiveCount(); active != 0 {
		t.Fatalf("expected ReducedMotion spring to settle immediately, ActiveCount=%d", active)
	}
	_ = math.NaN
}

func TestClippedOuterShadowTracksTransformAndOpacity(t *testing.T) {
	t.Parallel()
	tx := ui.NewState(float32(0))
	sc := ui.NewState(float32(1))
	op := ui.NewState(float32(1))
	clipped := ui.NewState(true)

	builds := 0
	tv := mustTestView(t, 240, 160, uitest.TestViewOptions{}, func(c *ui.Ctx) {
		builds++
		ui.Box(c).Fill().Bg(ui.Hex(0x10141c)).Body(func() {
			box := ui.Box(c.KeyStr("card")).Pos(20, 20).Size(ui.Fixed(40), ui.Fixed(40)).
				Radius(10).
				TransformOrigin(0.5, 0.5).
				TranslateX(ui.StateFloat(c, tx)).
				Scale(ui.StateFloat(c, sc)).
				Opacity(ui.StateFloat(c, op)).
				Bg(ui.Hex(0x2244aa))
			if clipped.Get(c) {
				box.CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
					Shadow(ui.Shadow{Blur: 10, OffsetY: 6, Color: ui.HexA(0xffffffdd)})
			}
		})
	})

	tv.StepFrame(0)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("frame 1 AuditParity: %v", err)
	}
	if got := tv.Harness.Surface.Scene().Layers().LiveCount(); got != 3 {
		t.Fatalf("frame 1: expected 3 live layers (root + transform wrapper + clipLayer), got LiveCount=%d", got)
	}
	bgPx := pxAt(tv, 5, 5)
	if !anyPixelChanged(tv, 24, 62, 56, 72, bgPx) {
		t.Fatal("frame 1: clipped outer shadow missing below initial card")
	}
	if anyPixelChanged(tv, 144, 62, 176, 72, bgPx) {
		t.Fatal("frame 1: unexpected shadow pixels at untransformed target")
	}

	// Translate +120 DIP and scale 0.5x around center (Zero Go rebuilds).
	beforeBuilds := builds
	tx.Set(120)
	sc.Set(0.5)
	tv.StepFrame(16 * time.Millisecond)
	if builds != beforeBuilds {
		t.Fatalf("reactive transform triggered %d unexpected rebuilds", builds-beforeBuilds)
	}
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("frame 2 (translated+scaled) AuditParity: %v", err)
	}
	if anyPixelChanged(tv, 18, 18, 62, 74, bgPx) {
		t.Fatal("frame 2: stale shadow or card remained at initial untransformed bounds")
	}
	// Card at tx=120, sc=0.5 occupies [150..170, 30..50]; shadow drops below y=51.
	if !anyPixelChanged(tv, 152, 52, 168, 62, bgPx) {
		t.Fatal("frame 2: clipped outer shadow failed to move/scale with card")
	}

	// Opacity 0 hides both card and its clipped outer shadow with zero ghosting.
	op.Set(0)
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("frame 3 (opacity=0) AuditParity: %v", err)
	}
	if anyPixelChanged(tv, 140, 20, 180, 75, bgPx) {
		t.Fatal("frame 3: ghost shadow or card visible at opacity=0")
	}

	// Restore and remove clip/shadow cleanly with zero leaked clip layers.
	op.Set(1)
	clipped.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if err := tv.AuditParity(2); err != nil {
		t.Fatalf("frame 4 (clip removed) AuditParity: %v", err)
	}
	if got := tv.Harness.Surface.Scene().Layers().LiveCount(); got != 2 {
		t.Fatalf("frame 4: expected 2 live layers (root + transform layer) after freeing clipLayer, got LiveCount=%d", got)
	}
}

func TestZOrderContainerPaintsChildrenAboveOwnBackground(t *testing.T) {
	t.Parallel()
	tv := mustTestView(t, 200, 120, uitest.TestViewOptions{Backend: "software"}, func(c *ui.Ctx) {
		ui.ZStack(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x111111)).Body(func() {
			// Sibling underneath at ZOrder(5).
			ui.Box(c.KeyStr("under")).Pos(10, 10).Size(ui.Px(160), ui.Px(80)).ZOrder(5).Bg(ui.Hex(0x1D4ED8))

			// Container at ZOrder(12) whose children default to ZOrder(0):
			// container Bg must paint above "under" (Z=5), yet BELOW its own child (Z=0).
			ui.Row(c.KeyStr("banner")).
				Float().
				ZOrder(12).
				Pos(20, 20).
				Size(ui.Px(140), ui.Px(40)).
				Bg(ui.Hex(0x181818)).
				Align(ui.AlignStart, ui.AlignCenter).
				Pad(ui.PadXY(12, 0)).
				Body(func() {
					ui.Box(c.KeyStr("child-dot")).Size(ui.Px(16), ui.Px(16)).Bg(ui.Hex(0xF59E0B))
				})
		})
	})
	defer tv.Close()
	tv.StepFrame(0)

	// Child box at (32..48, 32..48) must be bright amber, NOT occluded by parent Bg (#181818).
	childPx := pxAt(tv, 40, 40)
	if childPx[0] < 200 || childPx[1] < 120 || childPx[2] > 40 {
		t.Fatalf("expected child box to paint above parent ZOrder(12) Bg, got RGBA=%v", childPx)
	}
	// Parent container area outside child at (100, 40) must paint parent Bg (#181818) ABOVE sibling ZOrder(5) (#1D4ED8).
	parentPx := pxAt(tv, 100, 40)
	if parentPx[0] > 40 || parentPx[1] > 40 || parentPx[2] > 40 {
		t.Fatalf("expected ZOrder(12) container Bg to paint above ZOrder(5) sibling, got RGBA=%v", parentPx)
	}
}

func TestBorderedClipRoundedClipsChildrenToInnerPaddingBox(t *testing.T) {
	t.Parallel()
	tv := mustTestView(t, 140, 100, uitest.TestViewOptions{Backend: "software"}, func(c *ui.Ctx) {
		ui.Box(c.KeyStr("bg")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x101014)).Body(func() {
			ui.Col(c.KeyStr("card")).
				Pos(20, 20).
				Size(ui.Px(100), ui.Px(60)).
				Radius(10).
				Bg(ui.Hex(0x181818)).
				Border(ui.Border{Width: 2, Color: ui.Hex(0x3B82F6)}).
				Clip(ui.ClipRounded).
				Body(func() {
					// Full-bleed header child must clip cleanly inside the 2px border stroke and 8px inner radius.
					ui.Row(c.KeyStr("hdr")).Size(ui.Fill, ui.Px(24)).Bg(ui.Hex(0xEF4444))
				})
		})
	})
	defer tv.Close()
	tv.StepFrame(0)

	// Top border midpoint (x=70, y=20..21) must remain bright blue border, not overwritten by red child.
	for _, y := range []int{20, 21} {
		px := pxAt(tv, 70, y)
		if px[0] > 80 || px[2] < 200 {
			t.Fatalf("top border at (70,%d) was overwritten by child: RGBA=%v", y, px)
		}
	}
	// Outer top-right corner box vertex (x=119, y=20) is outside radius 10 and must be dark background, not red leak.
	cornerPx := pxAt(tv, 119, 20)
	if cornerPx[0] > 40 || cornerPx[1] > 40 || cornerPx[2] > 40 {
		t.Fatalf("unexpected corner leak at (119,20): RGBA=%v", cornerPx)
	}
	// Interior of header below top border (x=70, y=30) must be bright red.
	hdrPx := pxAt(tv, 70, 30)
	if hdrPx[0] < 210 || hdrPx[1] > 90 || hdrPx[2] > 90 {
		t.Fatalf("expected red header interior at (70,30), got RGBA=%v", hdrPx)
	}
}

func TestUnlayeredContainerPaintsNegativeZChildAboveOwnBackground(t *testing.T) {
	t.Parallel()
	thumbZ := ui.NewState[int32](-1)
	showThumb := ui.NewState(true)
	tv := mustTestView(t, 120, 120, uitest.TestViewOptions{Backend: "software"}, func(c *ui.Ctx) {
		ui.ZStack(c.KeyStr("root")).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x111111)).Body(func() {
			// Sibling underneath the switcher container.
			ui.Box(c.KeyStr("under")).Pos(10, 10).Size(ui.Px(100), ui.Px(100)).Bg(ui.Hex(0x1D4ED8))

			// Switcher-like unlayered container (ZOrder 0, Opacity 1, Bg #181818)
			// holding a floating ZOrder(-1) active thumb behind a ZOrder(0) icon.
			ui.Col(c.KeyStr("switcher")).
				Float().
				Pos(20, 20).
				Size(ui.Px(40), ui.Px(76)).
				Bg(ui.Hex(0x181818)).
				Body(func() {
					if showThumb.Get(c) {
						ui.Box(c.KeyStr("thumb")).
							Float().
							Pos(2, 2).
							Size(ui.Px(36), ui.Px(36)).
							Bg(ui.Hex(0xFFFFFF)).
							ZOrder(thumbZ.Get(c))
					}
					ui.Box(c.KeyStr("btn")).
						Float().
						Pos(12, 12).
						Size(ui.Px(16), ui.Px(16)).
						Bg(ui.Hex(0x22C55E))
				})
		})
	})
	defer tv.Close()
	tv.StepFrame(0)

	// ZOrder(-1) thumb at (25, 25) must be white (above container #181818 Bg).
	if got := pxAt(tv, 25, 25); got[0] < 240 || got[1] < 240 || got[2] < 240 {
		t.Fatalf("negative-ZOrder thumb at (25,25) hidden behind parent Bg: got RGBA=%v", got)
	}
	// ZOrder(0) button center at (40, 40) must be green (above white ZOrder(-1) thumb).
	if got := pxAt(tv, 40, 40); got[0] > 80 || got[1] < 180 || got[2] > 120 {
		t.Fatalf("ZOrder(0) child at (40,40) occluded by thumb: got RGBA=%v", got)
	}
	// Switcher Bg outside thumb at (40, 80) must be #181818 (above blue #1D4ED8 sibling underneath).
	if got := pxAt(tv, 40, 80); got[0] > 40 || got[1] > 40 || got[2] > 40 {
		t.Fatalf("switcher Bg at (40,80) = %v, want dark #181818 above blue sibling", got)
	}

	// Flipping thumb to ZOrder(0) restores normal paint order cleanly, and toggling back keeps working.
	thumbZ.Set(0)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 25, 25); got[0] < 240 || got[1] < 240 || got[2] < 240 {
		t.Fatalf("ZOrder(0) thumb at (25,25) = %v, want white", got)
	}
	thumbZ.Set(-1)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 25, 25); got[0] < 240 || got[1] < 240 || got[2] < 240 {
		t.Fatalf("re-enabled negative-ZOrder thumb at (25,25) = %v, want white", got)
	}
	// Unmounting the negative-ZOrder child leaves dark switcher Bg clean.
	showThumb.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if got := pxAt(tv, 25, 25); got[0] > 40 || got[1] > 40 || got[2] > 40 {
		t.Fatalf("after unmounting thumb (25,25) = %v, want dark #181818", got)
	}
}
