package ui_test

import (
	"bytes"
	"fmt"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

type disposeCounter struct {
	n *atomic.Int32
}

func (d disposeCounter) Dispose() { d.n.Add(1) }

type closeCounter struct {
	n *atomic.Int32
}

func (c closeCounter) Close() error {
	c.n.Add(1)
	return nil
}

func TestStructSizesAndPointerFree(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(ui.Color{}); got != 20 {
		t.Fatalf("sizeof(ui.Color) = %d, want 20", got)
	}
	if got := unsafe.Sizeof(ui.Float{}); got != 8 {
		t.Fatalf("sizeof(ui.Float) = %d, want 8", got)
	}
	if got := unsafe.Sizeof(ui.Handle{}); got != 16 {
		t.Fatalf("sizeof(ui.Handle) = %d, want 16", got)
	}
}

func TestScopeIsolationAndChunkPacking(t *testing.T) {
	t.Parallel()
	var rootBuilds, scopeABuilds, scopeBBuilds int
	countB := ui.NewState(1)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Scope(c, func(c *ui.Ctx) {
				scopeABuilds++
				ui.Box(c).Size(ui.Fixed(80), ui.Fixed(24)).Bg(ui.Hex(0x224466))
			})
			ui.Scope(c, func(c *ui.Ctx) {
				scopeBBuilds++
				v := countB.Get(c)
				ui.Col(c).Size(ui.Fill, ui.Fixed(240)).Body(func() {
					for i := range 100 {
						col := ui.Hex(0x334455)
						if i == 0 && v%2 == 0 {
							col = ui.Hex(0xcc4422)
						}
						ui.Key(c, i, func() {
							ui.Box(c).Size(ui.Fixed(12), ui.Fixed(2)).Bg(col)
						})
					}
				})
			})
		})
	}, uitest.TestViewOptions{Width: 320, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if rootBuilds != 1 || scopeABuilds != 1 || scopeBBuilds != 1 {
		t.Fatalf("initial builds = (%d, %d, %d), want (1, 1, 1)", rootBuilds, scopeABuilds, scopeBBuilds)
	}
	if chunks := tv.Harness.Surface.Scene().Slab().LiveChunks(); chunks > 3 {
		t.Fatalf("expected 100 static siblings packed into <= 3 ChunkIDs, got %d", chunks)
	}

	_, _, pixBefore := tv.Readback()
	snapBefore := bytes.Clone(pixBefore)

	countB.Set(2)
	tv.StepFrame(16 * time.Millisecond)

	if rootBuilds != 1 {
		t.Fatalf("expected 0 extra root rebuilds, got rootBuilds=%d", rootBuilds)
	}
	if scopeABuilds != 1 {
		t.Fatalf("expected Scope A clean (1 build), got %d", scopeABuilds)
	}
	if scopeBBuilds != 2 {
		t.Fatalf("expected ONLY Scope B rebuilt (2), got %d", scopeBBuilds)
	}
	_, _, pixAfter := tv.Readback()
	if bytes.Equal(snapBefore, pixAfter) {
		t.Fatal("expected updated Scope B pixel output")
	}
	if err := tv.AuditParity(0); err != nil {
		t.Fatalf("AuditParity: %v", err)
	}
}

func TestUseDeterministicDispose(t *testing.T) {
	t.Parallel()
	var disposes, closes atomic.Int32
	show := ui.NewState(true)
	slotKey := ui.NewState("k1")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			if show.Get(c) {
				ui.Scope(c, func(c *ui.Ctx) {
					ui.Key(c, slotKey.Get(c), func() {
						_ = ui.Use(c, func() disposeCounter {
							return disposeCounter{n: &disposes}
						})
					})
					_ = ui.Use(c, func() closeCounter {
						return closeCounter{n: &closes}
					})
					ui.Box(c).Size(ui.Fixed(20), ui.Fixed(20)).Bg(ui.Hex(0x112233))
				})
			}
		})
	}, uitest.TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if disposes.Load() != 0 || closes.Load() != 0 {
		t.Fatalf("unexpected early dispose/close: %d/%d", disposes.Load(), closes.Load())
	}

	// Switch Use key -> disposes old "k1" once without disposing "closer".
	slotKey.Set("k2")
	tv.StepFrame(16 * time.Millisecond)
	if disposes.Load() != 1 || closes.Load() != 0 {
		t.Fatalf("after key switch want dispose=1 close=0, got %d/%d", disposes.Load(), closes.Load())
	}

	// Unmount scope -> disposes remaining "k2" and "closer" once.
	show.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if disposes.Load() != 2 || closes.Load() != 1 {
		t.Fatalf("after unmount want dispose=2 close=1, got %d/%d", disposes.Load(), closes.Load())
	}

	// Subsequent frame must not double-dispose.
	tv.StepFrame(16 * time.Millisecond)
	if disposes.Load() != 2 || closes.Load() != 1 {
		t.Fatalf("double dispose detected: %d/%d", disposes.Load(), closes.Load())
	}
}

func TestContextAcrossPartialScopeRebuild(t *testing.T) {
	t.Parallel()
	accentKey := ui.NewContext(ui.Hex(0x000000))
	parentAccent := ui.NewState(ui.Hex(0x11aa44))
	childTicks := ui.NewState(0)
	var parentBuilds, childBuilds int
	var seenColors []ui.Color

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		parentBuilds++
		acc := parentAccent.Get(c)
		ui.Provide(c, accentKey, acc, func() {
			ui.Box(c).Body(func() {
				ui.Scope(c, func(c *ui.Ctx) {
					childBuilds++
					_ = childTicks.Get(c)
					got := ui.Read(c, accentKey)
					seenColors = append(seenColors, got)
					ui.Box(c).Size(ui.Fixed(60), ui.Fixed(60)).Bg(got)
				})
			})
		})
	}, uitest.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if parentBuilds != 1 || childBuilds != 1 || len(seenColors) != 1 || seenColors[0] != ui.Hex(0x11aa44) {
		t.Fatalf("initial context mismatch: builds=(%d,%d) seen=%v", parentBuilds, childBuilds, seenColors)
	}

	// Partial child rebuild reads preserved parent Context without rebuilding parent.
	childTicks.Set(1)
	tv.StepFrame(16 * time.Millisecond)
	if parentBuilds != 1 || childBuilds != 2 || seenColors[1] != ui.Hex(0x11aa44) {
		t.Fatalf("partial child rebuild context mismatch: builds=(%d,%d) seen=%v", parentBuilds, childBuilds, seenColors)
	}

	// Parent Provide update propagates cleanly to child scope.
	parentAccent.Set(ui.Hex(0xcc3355))
	tv.StepFrame(16 * time.Millisecond)
	if parentBuilds != 2 || childBuilds != 3 || seenColors[2] != ui.Hex(0xcc3355) {
		t.Fatalf("parent Provide propagation mismatch: builds=(%d,%d) seen=%v", parentBuilds, childBuilds, seenColors)
	}
}

func TestStateConcurrentGoroutines(t *testing.T) {
	t.Parallel()
	counter := ui.NewState(0)
	tint := ui.NewState(ui.Hex(0x204060))
	scalar := ui.NewState(float32(0.5))

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			v := counter.Get(c)
			_ = v
			ui.Box(c).Size(ui.Fixed(50), ui.Fixed(50)).
				Bg(ui.StateColor(c, tint)).
				Opacity(ui.StateFloat(c, scalar))
		})
	}, uitest.TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}

	tv.StepFrame(0)

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				counter.Update(func(v *int) { *v++ })
				if i%2 == 0 {
					tint.Set(ui.RGBA(float32((id*17+i)%10)/10, 0.4, 0.8, 1))
					tint.Touch()
				}
				scalar.Set(0.2 + 0.03*float32(i%20))
			}
		}(g)
	}
	for range 10 {
		tv.StepFrame(16 * time.Millisecond)
	}
	wg.Wait()
	tv.StepFrame(16 * time.Millisecond)

	if got := counter.Peek(); got != 200 {
		t.Fatalf("counter.Peek() = %d, want 200", got)
	}
	tv.Close()
	// Writes after Close must be safe no-ops without panics or races.
	counter.Set(999)
	tint.Set(ui.Hex(0xffffff))
}

func TestGPUBoundColorAndFloatZeroRebuild(t *testing.T) {
	t.Parallel()
	var builds int
	colA := ui.NewState(ui.Hex(0x1122cc))
	colB := ui.NewState(ui.Hex(0xdd4411))
	targetX := float32(0)

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		spr := ui.SpringFrom(c, 0, targetX, motion.SpringSnappy)
		mix := ui.Mix(c, ui.StateColor(c, colA), ui.StateColor(c, colB), ui.Const(0.5))
		ui.Box(c).Size(ui.Fill, ui.Fill).Body(func() {
			ui.Box(c).Size(ui.Fixed(40), ui.Fixed(40)).
				Pos(10, 10).
				Translate(spr, ui.Const(0)).
				Opacity(ui.Lerp(c, 0.4, 1.0, ui.StateFloat(c, ui.NewState(float32(0.5))))).
				Bg(mix)
		})
	}, uitest.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	// Kick off spring target at 80 and verify initial mount build.
	targetX = 80
	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("initial builds = %d, want 1", builds)
	}
	_, _, frame1 := tv.Readback()
	snap1 := bytes.Clone(frame1)

	for i := range 30 {
		if i == 10 {
			colA.Set(ui.Hex(0x22ee33))
		}
		tv.StepFrame(16 * time.Millisecond)
	}

	if builds != 1 {
		t.Fatalf("expected 0 Go rebuilds during reactive Color + Spring frames, got builds=%d", builds)
	}
	_, _, frameEnd := tv.Readback()
	if bytes.Equal(snap1, frameEnd) {
		t.Fatal("expected pixels to move/recolor during spring + StateColor animation")
	}
}

func TestTextStateLeafPatchZeroParentRebuild(t *testing.T) {
	t.Parallel()
	var builds int
	msg := ui.NewState("Hello")

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.PadAll(12)).Body(func() {
			ui.TextState(c, msg, text.Style{Size: 18}).Fg(ui.Hex(0xffffff))
		})
	}, uitest.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if builds != 1 {
		t.Fatalf("builds = %d, want 1", builds)
	}
	_, _, pix1 := tv.Readback()
	snap1 := bytes.Clone(pix1)

	msg.Set("Hello Etch L2.1")
	tv.StepFrame(16 * time.Millisecond)
	if builds != 1 {
		t.Fatalf("expected 0 parent rebuilds on TextState patch, got %d", builds)
	}
	_, _, pix2 := tv.Readback()
	if bytes.Equal(snap1, pix2) {
		t.Fatal("expected TextBlock pixels to change after State[string].Set")
	}
}

func TestChurnZeroLeaks10K(t *testing.T) {
	t.Parallel()
	const N = 10000
	mounted := ui.NewState(true)
	col := ui.NewState(ui.Hex(0x4488cc))
	var disposes atomic.Int32

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill, ui.Fill).Body(func() {
			if mounted.Get(c) {
				for i := range N {
					ui.Key(c, i, func() {
						// Mix literal fills, reactive fills, borders, shadows, springs, Use, and Text across 10k nodes.
						h := ui.Box(c).Size(ui.Fixed(20), ui.Fixed(4))
						switch i % 5 {
						case 0:
							h.Bg(ui.StateColor(c, col)).Radius(2)
						case 1:
							h.Bg(ui.Hex(0x223344)).Border(ui.Border{Width: 1, Color: ui.Hex(0x88aacc)})
						case 2:
							_ = ui.Use(c, func() disposeCounter { return disposeCounter{n: &disposes} })
							h.Bg(ui.Hex(0x556677)).Shadow(ui.Shadow{Blur: 2, Color: ui.HexA(0x00000044)})
						case 3:
							sp := ui.SpringFrom(c, 0, 1, motion.SpringSnappy)
							h.Bg(ui.Hex(0x667788)).Opacity(sp)
						default:
							h.Bg(ui.Hex(0x334455))
						}
					})
				}
			}
		})
	}, uitest.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	sc := tv.Harness.Surface.Scene()
	tbl := tv.Harness.Surface.Bindings()
	mot := tv.Harness.Surface.Motion()
	hitIdx := tv.Harness.Surface.Hit()

	baseLayers := sc.Layers().LiveCount()
	baseParams := sc.Params().LiveCount()
	baseBrushes := len(sc.Brushes().Entries())
	baseChunks := sc.Slab().LiveChunks()
	baseBindings := tbl.LiveBindings()
	baseMotion := mot.ActiveCount()
	baseHits := hitIdx.Len()

	tv.StepFrame(0)
	stats := tv.View.Dev().ArenaStats()
	t.Logf("10k node ArenaStats: LiveNodes=%d LiveScopes=%d BytesPerNode=%.1f HotNodeSizeOf=%d",
		stats.LiveNodes, stats.LiveScopes, stats.BytesPerNode, stats.HotNodeSizeOf)
	if stats.LiveNodes < N {
		t.Fatalf("expected >= %d live nodes, got %d", N, stats.LiveNodes)
	}
	if stats.BytesPerNode > 500 {
		t.Fatalf("BytesPerNode = %.1f exceeds <= 500 B/node target", stats.BytesPerNode)
	}

	mounted.Set(false)
	tv.StepFrame(16 * time.Millisecond)

	if got := disposes.Load(); got != N/5 {
		t.Fatalf("disposes = %d, want %d", got, N/5)
	}
	if got := sc.Layers().LiveCount(); got != baseLayers {
		t.Fatalf("LayerTable leak: got %d, want baseline %d", got, baseLayers)
	}
	if got := sc.Params().LiveCount(); got != baseParams {
		t.Fatalf("ParamTable leak: got %d, want baseline %d", got, baseParams)
	}
	if got := len(sc.Brushes().Entries()); got != baseBrushes {
		t.Fatalf("BrushTable leak: got %d, want baseline %d", got, baseBrushes)
	}
	if got := sc.Slab().LiveChunks(); got != baseChunks {
		t.Fatalf("ChunkSlab leak: got %d, want baseline %d", got, baseChunks)
	}
	if got := tbl.LiveBindings(); got != baseBindings {
		t.Fatalf("binding.Table leak: got %d, want baseline %d", got, baseBindings)
	}
	if got := mot.ActiveCount(); got != baseMotion {
		t.Fatalf("motion.Manager leak: got %d, want baseline %d", got, baseMotion)
	}
	if got := hitIdx.Len(); got != baseHits {
		t.Fatalf("hit.Index leak: got %d, want baseline %d", got, baseHits)
	}
}

func TestAuditParityCrossBackend(t *testing.T) {
	t.Parallel()
	backends := []string{"software", "metal", "vulkan"}
	for _, bk := range backends {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			order := ui.NewState([]string{"a", "b", "c"})
			accent := ui.NewState(ui.Hex(0x2299dd))
			showExtra := ui.NewState(true)

			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.Col(c).Size(ui.Fill, ui.Fill).Pad(ui.PadAll(8)).Gap(6).
					Bg(ui.Hex(0x181a20)).Body(func() {
					ui.Row(c).Size(ui.Fill, ui.Fixed(44)).Gap(8).Body(func() {
						ui.Box(c).Size(ui.Fixed(60), ui.Fixed(40)).
							Radius(8).CornerStyle(ui.CornerContinuous).
							Bg(ui.Mix(c, ui.StateColor(c, accent), ui.Hex(0xffffff), ui.Const(0.25))).
							Border(ui.Border{Sides: [4]float32{2, 1, 2, 1}, Color: ui.Hex(0xffffff)}).
							Shadow(ui.Shadow{Blur: 4, OffsetY: 2, Color: ui.HexA(0x00000066)})
						ui.Box(c).Size(ui.Fixed(60), ui.Fixed(40)).
							Radius(6).Opacity(ui.F(0.85)).
							Bg(ui.Hex(0x3366aa)).
							Shadow(ui.Shadow{Blur: 3, Inset: true, OffsetY: 1, Color: ui.HexA(0x00000055)})
					})
					ui.Scope(c, func(c *ui.Ctx) {
						ui.Row(c).Size(ui.Fill, ui.Fixed(30)).Gap(6).Body(func() {
							for _, k := range order.Get(c) {
								ui.Key(c, k, func() {
									ui.Box(c).Size(ui.Fixed(36), ui.Fixed(26)).Radius(4).
										Bg(ui.Hex(0x557799)).Body(func() {
										ui.Text(c, k, text.Style{Size: 12}).Fg(ui.Hex(0xffffff))
									})
								})
							}
							if showExtra.Get(c) {
								ui.Key(c, "extra", func() {
									ui.Box(c).Size(ui.Fixed(26), ui.Fixed(26)).
										Border(ui.Border{Width: 1, Style: scene.BorderDashed, DashPeriod: 6, DashLen: 3, Color: ui.Hex(0xeecc44)})
								})
							}
						})
					})
				})
			}, uitest.TestViewOptions{Width: 240, Height: 140, Scale: 2, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s initial AuditParity: %v", bk, err)
			}

			// Reorder keys, mutate reactive color, and unmount "extra" incrementally.
			order.Set([]string{"c", "a", "b"})
			accent.Set(ui.Hex(0xdd5533))
			showExtra.Set(false)
			tv.StepFrame(16 * time.Millisecond)

			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s incremental AuditParity: %v", bk, err)
			}
			_ = fmt.Sprint(input.DirtyTree)
		})
	}
}

func TestProgressiveBackdropBlurOverScrollDrawsBlurAndBorder(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal", "vulkan"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			scrollSt := ui.NewScrollState()
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0a0f1c)).Body(func() {
					ui.Col(c).Size(ui.Fill, ui.Fill).Clip(ui.ClipRect).
						ScrollState(scrollSt, ui.ScrollOpts{Axes: ui.ScrollVertical}).
						Body(func() {
							// High-contrast vertical stripes across the top of the scroll view.
							ui.Row(c).Size(ui.Fill, ui.Px(140)).Body(func() {
								for i := range 10 {
									col := ui.Hex(0x0a0f1c)
									if i%2 == 1 {
										col = ui.Hex(0xf8fafc)
									}
									ui.Key(c, i, func() {
										ui.Box(c).Size(ui.Px(20), ui.Fill).Bg(col)
									})
								}
							})
						})
					ui.Row(c).Size(ui.Px(160), ui.Px(60)).Pos(20, 20).
						Bg(ui.RGBA(0.06, 0.09, 0.16, 0.35)).Radius(16).CornerStyle(ui.CornerContinuous).
						Blur(ui.Blur{Radius: 12, Backdrop: true, Progressive: true, DirY: 1, StartFrac: 0.0}).
						Border(ui.Border{Width: 2, Color: ui.Hex(0xfbbf24)})
				})
			}, uitest.TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity: %v", bk, err)
			}

			wPx, _, pixels := tv.Readback()
			if len(pixels) == 0 {
				t.Fatalf("%s Readback returned empty buffer", bk)
			}
			rgbaAt := func(x, y int) (r, g, b uint8) {
				off := (y*wPx + x) * 4
				return pixels[off], pixels[off+1], pixels[off+2]
			}

			// 1. Crisp border drawn ON TOP of backdrop blur (amber #fbbf24 along top edge center x=100, y=21).
			br, bgc, bb := rgbaAt(100, 21)
			if br < 180 || bgc < 120 || bb > 90 {
				t.Fatalf("%s expected amber border on top of backdrop blur at (100,21), got RGB=(%d,%d,%d)", bk, br, bgc, bb)
			}

			// 2. Dark stripe column (x=10 in stripe 0 -> x=30 inside pill at 20..40 is white stripe 1, x=40..60 is dark stripe 2).
			// At y=25 (near sharp top edge, DirY=1 -> pw ~ 0.08): white stripe x=30 is bright, dark stripe x=50 is dark (high contrast).
			topWr, _, _ := rgbaAt(30, 25)
			topDr, _, _ := rgbaAt(50, 25)
			topContrast := int(topWr) - int(topDr)

			// At y=72 (near blurred bottom edge, pw ~ 0.87): blur mixes adjacent dark/white 20px stripes together,
			// so bright stripe drops AND dark stripe lifts, reducing contrast substantially.
			botWr, _, _ := rgbaAt(30, 72)
			botDr, _, _ := rgbaAt(50, 72)
			botContrast := int(botWr) - int(botDr)

			if topContrast < 80 {
				t.Fatalf("%s expected sharp contrast near top edge (y=25), got white=%d dark=%d", bk, topWr, topDr)
			}
			if botDr <= topDr+10 || botContrast >= topContrast-25 {
				t.Fatalf("%s expected stronger progressive blur near bottom edge (y=72) over scrolling stripes: top=(w=%d,d=%d,c=%d) bot=(w=%d,d=%d,c=%d)",
					bk, topWr, topDr, topContrast, botWr, botDr, botContrast)
			}

			// 3. Monotonic mip-pyramid progression: mid-zone (y=48, pw=0.47) sits strictly
			// between top sharp zone and bottom heavy blur zone in contrast.
			midWr, _, _ := rgbaAt(30, 48)
			midDr, _, _ := rgbaAt(50, 48)
			midContrast := int(midWr) - int(midDr)
			if midContrast >= topContrast-10 || midContrast <= botContrast+5 {
				t.Fatalf("%s expected monotonic progressive blur contrast in mid-zone (y=48): top=%d mid=%d bot=%d",
					bk, topContrast, midContrast, botContrast)
			}
		})
	}
}

func TestTransformOriginStaticAnimatedAndHitTest(t *testing.T) {
	t.Parallel()
	scSt := ui.NewState(float32(0.5))
	hits := 0

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Box(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x000000)).Body(func() {
			// 1. Static center-pivoted scale 0.5 on 80x40 at (20,20): occupies (40..80, 30..50).
			ui.Box(c).Pos(20, 20).Size(ui.Px(80), ui.Px(40)).
				TransformOrigin(0.5, 0.5).Scale(ui.F(0.5)).Bg(ui.Hex(0x00ff00))

			// 2. Animated/reactive bottom-right (1,1) pivot on 60x40 at (120,20):
			// at scale=0.5 it anchors bottom-right at (180,60), occupying (150..180, 40..60).
			ui.Box(c).Pos(120, 20).Size(ui.Px(60), ui.Px(40)).
				TransformOrigin(1, 1).Scale(ui.StateFloat(c, scSt)).
				OnClick(func(*ui.InputEvent) { hits++ }).
				Bg(ui.Hex(0xff0000))
		})
	}, uitest.TestViewOptions{Width: 220, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	wPx, _, pix := tv.Readback()
	px := func(x, y int) (r, g, b uint8) {
		o := (y*wPx + x) * 4
		return pix[o], pix[o+1], pix[o+2]
	}

	// Verify static center pivot: (60,40) is inside (40..80,30..50) -> green; (25,25) is outside -> black.
	if _, g, _ := px(60, 40); g < 240 {
		t.Fatalf("static center-pivoted box missed center (60,40), g=%d", g)
	}
	if _, g, _ := px(25, 25); g > 10 {
		t.Fatalf("static center-pivoted box unexpectedly filled top-left (25,25), g=%d", g)
	}

	// Verify reactive bottom-right (1,1) pivot at scale=0.5: (170,55) is red; (125,25) is black.
	if r, _, _ := px(170, 55); r < 240 {
		t.Fatalf("animated (1,1) pivot missed (170,55), r=%d", r)
	}
	if r, _, _ := px(125, 25); r > 10 {
		t.Fatalf("animated (1,1) pivot unexpectedly filled (125,25), r=%d", r)
	}

	clickAt := func(x, y float64) {
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y})
		tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y})
	}

	// Hit-test parity: click inside scaled visual bounds (170,55) hits, click at unscaled top-left (125,25) misses.
	clickAt(125, 25)
	if hits != 0 {
		t.Fatalf("click outside visual bottom-right-pivoted box hit (hits=%d)", hits)
	}
	clickAt(170, 55)
	if hits != 1 {
		t.Fatalf("click inside visual bottom-right-pivoted box missed (hits=%d)", hits)
	}

	// Mutate scale -> 1.0 without rebuild; top-left (125,25) becomes red and clickable.
	scSt.Set(1.0)
	tv.StepFrame(16 * time.Millisecond)
	_, _, pix = tv.Readback()
	if r, _, _ := px(125, 25); r < 240 {
		t.Fatalf("scale=1.0 missed (125,25), r=%d", r)
	}
	clickAt(125, 25)
	if hits != 2 {
		t.Fatalf("click after scale=1.0 missed (hits=%d)", hits)
	}
}

func TestIsolatedBackdropSiblingDrawsForegroundParity(t *testing.T) {
	t.Parallel()
	var swPixels []byte
	var swW, swH int

	for _, bk := range []string{"software", "metal", "vulkan"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			opSt := ui.NewState(float32(0.5))
			scSt := ui.NewState(float32(0.85))
			tv, err := uitest.NewTestView(func(c *ui.Ctx) {
				ui.ZStack(c).Size(ui.Fill, ui.Fill).Bg(ui.Hex(0x0A0F1C)).Body(func() {
					ui.Col(c).Size(ui.Fill, ui.Fill).Opacity(ui.StateFloat(c, opSt)).Isolate(ui.BlendNormal).
						Pad(ui.Edge{Left: 12, Top: 12, Right: 12, Bottom: 12}).
						Body(func() {
							ui.Box(c).Size(ui.Px(100), ui.Px(80)).Bg(ui.Hex(0x162033)).Radius(10)
						})
					ui.Col(c).Pos(40, 20).Size(ui.Px(120), ui.Px(100)).
						TransformOrigin(0.5, 0.5).Translate(ui.F(-10), ui.F(-5)).Scale(ui.StateFloat(c, scSt)).
						Bg(ui.Hex(0x38BDF8)).Radius(12).CornerStyle(ui.CornerContinuous).Clip(ui.ClipRounded).
						Pad(ui.Edge{Left: 12, Top: 10}).
						Body(func() {
							ui.Text(c, "Foreground", text.Style{Size: 13, Weight: 700}).Fg(ui.Hex(0x0F172A))
						})
				})
			}, uitest.TestViewOptions{Width: 200, Height: 160, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity: %v", bk, err)
			}

			wPx, hPx, pix := tv.Readback()
			if len(pix) == 0 {
				t.Fatalf("%s Readback returned empty buffer", bk)
			}
			// Foreground box is at (40,20) 120x100 with center (100,70), translated (-10,-5) -> center (90,65).
			off := (65*wPx + 90) * 4
			r, g, b := pix[off], pix[off+1], pix[off+2]
			if r > 90 || g < 160 || b < 220 {
				t.Fatalf("%s missing cyan foreground sibling at (90,65): got RGB=(%d,%d,%d)", bk, r, g, b)
			}

			if bk == "software" {
				swW, swH = wPx, hPx
				swPixels = append([]byte(nil), pix...)
				return
			}
			if wPx != swW || hPx != swH || len(pix) != len(swPixels) {
				t.Fatalf("%s readback dims=(%d,%d) want (%d,%d)", bk, wPx, hPx, swW, swH)
			}
			maxDiff := 0
			mismatches := 0
			for i := 0; i < len(pix); i += 4 {
				dr := int(pix[i]) - int(swPixels[i])
				dg := int(pix[i+1]) - int(swPixels[i+1])
				db := int(pix[i+2]) - int(swPixels[i+2])
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				d := max(dr, max(dg, db))
				if d > maxDiff {
					maxDiff = d
				}
				if d > 12 {
					mismatches++
				}
			}
			if mismatches > 40 {
				t.Fatalf("%s vs software pixel parity failed: mismatches(>12)=%d maxDiff=%d", bk, mismatches, maxDiff)
			}
		})
	}
}
