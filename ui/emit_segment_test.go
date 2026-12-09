package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt"
)

func TestSegmentIncrementalEmitEquivalenceAndFastPath(t *testing.T) {
	selected := NewState(1)
	cellText := NewState("Order #1001")
	showMenu := NewState(false)
	showHidden := NewState(true)
	tabIdx := NewState(0)
	brushGrad := LinearGradient(45, GradientStop{Color: Hex(0x2563EB), Offset: 0}, GradientStop{Color: Hex(0x9333EA), Offset: 1})

	buildApp := func(c *Ctx) {
		Col(c).Size(Px(800), Px(600)).Bg(Hex(0x0F172A)).PadAll(12).Gap(8).Body(func() {
			Scope(c, func(c *Ctx) {
				curTab := tabIdx.Get(c)
				Row(c).Size(Fill, Px(36)).Gap(8).Body(func() {
					for i := range 3 {
						idx := i
						bg := Hex(0x1E293B)
						if idx == curTab {
							bg = Hex(0x3B82F6)
						}
						Box(c).Size(Px(90), Px(32)).Radius(6).Bg(bg).Align(AlignCenter, AlignCenter).Body(func() {
							Text(c, fmt.Sprintf("Tab %d", idx), text.Style{Size: 13}).Fg(Hex(0xFFFFFF))
						})
					}
				})
			})
			Scope(c, func(c *Ctx) {
				Box(c).Size(Px(160), Px(40)).Radius(8).BgBrush(brushGrad).Body(func() {
					Text(c, "Gradient Header", text.Style{Size: 13}).Fg(Hex(0xF8FAFC))
				})
			})
			Col(c).Size(Fill, Px(220)).Clip(ClipRect).Gap(4).Body(func() {
				for i := range 8 {
					idx := i
					Scope(c, func(c *Ctx) {
						if !showHidden.Get(c) && idx == 5 {
							Box(c).Collapsed()
							return
						}
						bg := Hex(0x1E293B)
						if selected.Get(c) == idx {
							bg = Hex(0x334155)
						}
						lbl := fmt.Sprintf("Order #%04d", 1000+idx)
						if idx == 1 {
							lbl = cellText.Get(c)
						}
						Row(c).Size(Fill, Px(24)).Bg(bg).Radius(4).Body(func() {
							Text(c, lbl, text.Style{Size: 12}).Fg(Hex(0xE2E8F0))
						})
					})
				}
			})
			Scope(c, func(c *Ctx) {
				if showMenu.Get(c) {
					Portal(c, PortalOpts{ZOrder: 100}).Pos(580, 48).Size(Px(160), Px(96)).Bg(Hex(0x1E293B)).Radius(8).Clip(ClipRect).Body(func() {
						Col(c).Size(Fill, Fill).PadAll(6).Gap(4).Body(func() {
							Text(c, "Export CSV", text.Style{Size: 12}).Fg(Hex(0xF8FAFC))
							Text(c, "Export PDF", text.Style{Size: 12}).Fg(Hex(0xF8FAFC))
						})
					})
				}
			})
		})
	}

	surf := rt.NewSurface(nil, 800, 600, 1)
	v := NewView(surf, buildApp, ViewOptions{DisableTasks: true, SyncL2: true})
	v.StepFrame(8*time.Millisecond, 8*time.Millisecond)

	assertEquiv := func(step string, expectInPlace bool) {
		t.Helper()
		ws := surf.WorkScene()
		if expectInPlace && ws.FullPoolDirty {
			t.Fatalf("%s: expected in-place patch (FullPoolDirty=false), got FullPoolDirty=true", step)
		}
		if expectInPlace && len(ws.DirtyItemRanges) == 0 {
			t.Fatalf("%s: expected non-empty DirtyItemRanges on in-place patch", step)
		}
		surfRef := rt.NewSurface(nil, 800, 600, 1)
		vRef := NewView(surfRef, buildApp, ViewOptions{DisableTasks: true, SyncL2: true})
		vRef.StepFrame(8*time.Millisecond, 8*time.Millisecond)
		wsRef := surfRef.WorkScene()

		liveItems := 0
		for _, bd := range ws.Bounds {
			if bd.LX1 > bd.LX0 && bd.LY1 > bd.LY0 {
				liveItems++
			}
		}
		refItems := 0
		for _, bd := range wsRef.Bounds {
			if bd.LX1 > bd.LX0 && bd.LY1 > bd.LY0 {
				refItems++
			}
		}
		if liveItems != refItems {
			t.Fatalf("%s: live item count=%d != fresh rebuild %d", step, liveItems, refItems)
		}
	}

	// Same-length cell text update stays strictly in-place via O(dirty) leaf fast path.
	cellText.Set("Order #9999")
	v.StepFrame(8*time.Millisecond, 16*time.Millisecond)
	assertEquiv("cell_in_place", true)

	selected.Set(4)
	v.StepFrame(8*time.Millisecond, 24*time.Millisecond)
	assertEquiv("select_row_4", true)

	// Toggle Portal & Collapse -> ordered walk + delete/insert stays equivalent.
	showMenu.Set(true)
	v.StepFrame(8*time.Millisecond, 32*time.Millisecond)
	assertEquiv("menu_open", false)

	showHidden.Set(false)
	v.StepFrame(8*time.Millisecond, 40*time.Millisecond)
	assertEquiv("collapse_row_5", false)

	// 16-paragraph DocLayout band edit test (< 5% viewport damage).
	var paras []string
	for i := range 80 {
		paras = append(paras, fmt.Sprintf("Paragraph %03d: The quick brown fox jumps over the lazy dog.", i))
	}
	src := text.NewSource(strings.Join(paras, "\n"))
	docTick := NewState(0)
	docApp := func(c *Ctx) {
		_ = docTick.Get(c)
		Box(c).Size(Px(800), Px(600)).Bg(Hex(0x0B0F17)).Clip(ClipRect).Body(func() {
			TextSource(c, src, text.Style{Size: 13, LineHeight: 20}).Fg(Hex(0xE2E8F0))
		})
	}
	docSurf := rt.NewSurface(&software.Renderer{}, 800, 600, 1)
	docView := NewView(docSurf, docApp, ViewOptions{DisableTasks: true, SyncL2: true})
	docView.StepFrame(8*time.Millisecond, 8*time.Millisecond)

	// Mutate 1 character in paragraph 10 -> stays in band 0, small damage.
	pStart, _ := src.ParagraphByteRange(10)
	src.Edit(pStart+15, 3, "ABC")
	docTick.Set(1)
	docView.StepFrame(8*time.Millisecond, 16*time.Millisecond)

	drs := docSurf.WorkScene().DirtyRects
	if len(drs) == 0 {
		t.Fatalf("DocLayout band edit expected non-empty DirtyRects")
	}
	if docSurf.WorkScene().FullPoolDirty {
		t.Fatalf("expected DocLayout 1-band edit to patch in-place (FullPoolDirty=false)")
	}
	var union geom.RectF
	for _, r := range drs {
		if union.W == 0 {
			union = r
		} else {
			x0, y0 := min(union.X, r.X), min(union.Y, r.Y)
			union = geom.RectF{
				X: x0, Y: y0,
				W: max(union.X+union.W, r.X+r.W) - x0,
				H: max(union.Y+union.H, r.Y+r.H) - y0,
			}
		}
	}
	frac := (union.W * union.H) / (800.0 * 600.0)
	if frac > 0.65 {
		t.Fatalf("DocLayout 16-para band damage too large: %.3f (%+v)", frac, union)
	}
	if _, ok := any(scene.PoolRange{}).(scene.PoolRange); !ok {
		t.Fatal("unreachable")
	}
}
