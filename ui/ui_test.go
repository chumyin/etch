package ui_test

import (
	"bytes"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/ui"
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
	var rootBuilds, scopeABuilds, scopeBBuilds int
	countB := ui.NewState(1)

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		rootBuilds++
		ui.Col(c).Size(ui.Fill(1), ui.Fill(1)).Body(func() {
			ui.Scope(c, "scopeA", func(c *ui.Ctx) {
				scopeABuilds++
				ui.Box(c).Size(ui.Fixed(80), ui.Fixed(24)).Bg(ui.Hex(0x224466))
			})
			ui.Scope(c, "scopeB", func(c *ui.Ctx) {
				scopeBBuilds++
				v := countB.Get(c)
				ui.Col(c).Size(ui.Fill(1), ui.Fixed(240)).Body(func() {
					for i := range 100 {
						col := ui.Hex(0x334455)
						if i == 0 && v%2 == 0 {
							col = ui.Hex(0xcc4422)
						}
						ui.Box(c.KeyInt(i)).Size(ui.Fixed(12), ui.Fixed(2)).Bg(col)
					}
				})
			})
		})
	}, ui.TestViewOptions{Width: 320, Height: 300, Scale: 1, Backend: "software"})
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
	var disposes, closes atomic.Int32
	show := ui.NewState(true)
	slotKey := ui.NewState("k1")

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			if show.Get(c) {
				ui.Scope(c, "inner", func(c *ui.Ctx) {
					_ = ui.Use(c, slotKey.Get(c), func() disposeCounter {
						return disposeCounter{n: &disposes}
					})
					_ = ui.Use(c, "closer", func() closeCounter {
						return closeCounter{n: &closes}
					})
					ui.Box(c).Size(ui.Fixed(20), ui.Fixed(20)).Bg(ui.Hex(0x112233))
				})
			}
		})
	}, ui.TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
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
	accentKey := ui.NewContext(ui.Hex(0x000000))
	parentAccent := ui.NewState(ui.Hex(0x11aa44))
	childTicks := ui.NewState(0)
	var parentBuilds, childBuilds int
	var seenColors []ui.Color

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		parentBuilds++
		acc := parentAccent.Get(c)
		ui.Provide(c, accentKey, acc, func() {
			ui.Box(c).Body(func() {
				ui.Scope(c, "leaf", func(c *ui.Ctx) {
					childBuilds++
					_ = childTicks.Get(c)
					got := ui.Read(c, accentKey)
					seenColors = append(seenColors, got)
					ui.Box(c).Size(ui.Fixed(60), ui.Fixed(60)).Bg(got)
				})
			})
		})
	}, ui.TestViewOptions{Width: 100, Height: 100, Scale: 1, Backend: "software"})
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
	counter := ui.NewState(0)
	tint := ui.NewState(ui.Hex(0x204060))
	scalar := ui.NewState(float32(0.5))

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Body(func() {
			v := counter.Get(c)
			_ = v
			ui.Box(c).Size(ui.Fixed(50), ui.Fixed(50)).
				Bg(ui.StateColor(c, tint)).
				OpacityFloat(ui.StateFloat(c, scalar))
		})
	}, ui.TestViewOptions{Width: 120, Height: 120, Scale: 1, Backend: "software"})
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
	var builds int
	colA := ui.NewState(ui.Hex(0x1122cc))
	colB := ui.NewState(ui.Hex(0xdd4411))
	targetX := float32(0)

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		builds++
		spr := ui.SpringFrom(c, "slide", 0, targetX, motion.SpringSnappy)
		mix := ui.Mix(c, ui.StateColor(c, colA), ui.StateColor(c, colB), ui.Const(0.5))
		ui.Box(c).Size(ui.Fill(1), ui.Fill(1)).Body(func() {
			ui.Box(c).Size(ui.Fixed(40), ui.Fixed(40)).
				Pos(10, 10).
				TranslateFloat(spr, ui.Const(0)).
				OpacityFloat(ui.Lerp(c, 0.4, 1.0, ui.StateFloat(c, ui.NewState(float32(0.5))))).
				Bg(mix)
		})
	}, ui.TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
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
	var builds int
	msg := ui.NewState("Hello")

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		builds++
		ui.Col(c).Size(ui.Fill(1), ui.Fill(1)).Pad(ui.PadAll(12)).Body(func() {
			ui.TextState(c, msg, text.Style{Size: 18}).Color(ui.Hex(0xffffff))
		})
	}, ui.TestViewOptions{Width: 240, Height: 80, Scale: 1, Backend: "software"})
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
	const N = 10000
	mounted := ui.NewState(true)
	col := ui.NewState(ui.Hex(0x4488cc))
	var disposes atomic.Int32

	tv, err := ui.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Fill(1), ui.Fill(1)).Body(func() {
			if mounted.Get(c) {
				for i := range N {
					// Mix literal fills, reactive fills, borders, shadows, springs, Use, and Text across 10k nodes.
					h := ui.Box(c.KeyInt(i)).Size(ui.Fixed(20), ui.Fixed(4))
					switch i % 5 {
					case 0:
						h.Bg(ui.StateColor(c, col)).Radius(2)
					case 1:
						h.Bg(ui.Hex(0x223344)).Border(ui.Border{Width: 1, Color: ui.Hex(0x88aacc)})
					case 2:
						_ = ui.Use(c, i, func() disposeCounter { return disposeCounter{n: &disposes} })
						h.Bg(ui.Hex(0x556677)).Shadow(ui.Shadow{Blur: 2, Color: ui.HexA(0x00000044)})
					case 3:
						sp := ui.SpringFrom(c, i, 0, 1, motion.SpringSnappy)
						h.Bg(ui.Hex(0x667788)).OpacityFloat(sp)
					default:
						h.Bg(ui.Hex(0x334455))
					}
				}
			}
		})
	}, ui.TestViewOptions{Width: 320, Height: 240, Scale: 1, Backend: "software"})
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
	stats := tv.View.ArenaStats()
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
	backends := []string{"software", "metal", "vulkan"}
	for _, bk := range backends {
		t.Run(bk, func(t *testing.T) {
			order := ui.NewState([]string{"a", "b", "c"})
			accent := ui.NewState(ui.Hex(0x2299dd))
			showExtra := ui.NewState(true)

			tv, err := ui.NewTestView(func(c *ui.Ctx) {
				ui.Col(c).Size(ui.Fill(1), ui.Fill(1)).Pad(ui.PadAll(8)).Gap(6).
					Bg(ui.Hex(0x181a20)).Body(func() {
					ui.Row(c).Size(ui.Fill(1), ui.Fixed(44)).Gap(8).Body(func() {
						ui.Box(c).Size(ui.Fixed(60), ui.Fixed(40)).
							Radius(8).Squircle(true).
							Bg(ui.Mix(c, ui.StateColor(c, accent), ui.Hex(0xffffff), ui.Const(0.25))).
							Border(ui.Border{Sides: [4]float32{2, 1, 2, 1}, Color: ui.Hex(0xffffff)}).
							Shadow(ui.Shadow{Blur: 4, OffsetY: 2, Color: ui.HexA(0x00000066)})
						ui.Box(c).Size(ui.Fixed(60), ui.Fixed(40)).
							Radius(6).Opacity(0.85).
							Bg(ui.Hex(0x3366aa)).
							Shadow(ui.Shadow{Blur: 3, Inset: true, OffsetY: 1, Color: ui.HexA(0x00000055)})
					})
					ui.Scope(c, "list", func(c *ui.Ctx) {
						ui.Row(c).Size(ui.Fill(1), ui.Fixed(30)).Gap(6).Body(func() {
							for _, k := range order.Get(c) {
								ui.Box(c.KeyStr(k)).Size(ui.Fixed(36), ui.Fixed(26)).Radius(4).
									Bg(ui.Hex(0x557799)).Body(func() {
									ui.Text(c, k, text.Style{Size: 12}).Color(ui.Hex(0xffffff))
								})
							}
							if showExtra.Get(c) {
								ui.Box(c.KeyStr("extra")).Size(ui.Fixed(26), ui.Fixed(26)).
									Border(ui.Border{Width: 1, Style: scene.BorderDashed, DashPeriod: 6, DashLen: 3, Color: ui.Hex(0xeecc44)})
							}
						})
					})
				})
			}, ui.TestViewOptions{Width: 240, Height: 140, Scale: 2, Backend: bk})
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
			_ = fmt.Sprint(geom.DirtyTree)
		})
	}
}
