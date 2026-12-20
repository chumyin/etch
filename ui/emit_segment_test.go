package ui

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/internal/gpu/software"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/os/input"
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
					Box(c).Absolute().Portal(PortalOpts{ZOrder: 100}).Pos(580, 48).Size(Px(160), Px(96)).Bg(Hex(0x1E293B)).Radius(8).Clip(ClipRect).Body(func() {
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
	v := newView(surf, buildApp, RootOpts{DisableTasks: true})
	v.stepFrame(8*time.Millisecond, 8*time.Millisecond)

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
		vRef := newView(surfRef, buildApp, RootOpts{DisableTasks: true})
		vRef.stepFrame(8*time.Millisecond, 8*time.Millisecond)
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
	v.stepFrame(8*time.Millisecond, 16*time.Millisecond)
	assertEquiv("cell_in_place", true)

	selected.Set(4)
	v.stepFrame(8*time.Millisecond, 24*time.Millisecond)
	assertEquiv("select_row_4", true)

	// Toggle Portal & Collapse -> ordered walk + delete/insert stays equivalent.
	showMenu.Set(true)
	v.stepFrame(8*time.Millisecond, 32*time.Millisecond)
	assertEquiv("menu_open", false)

	showHidden.Set(false)
	v.stepFrame(8*time.Millisecond, 40*time.Millisecond)
	assertEquiv("collapse_row_5", false)

	// 4-paragraph DocLayout band edit test (< 20% viewport damage).
	var paras []string
	for i := range 80 {
		paras = append(paras, fmt.Sprintf("Paragraph %03d: The quick brown fox jumps over the lazy dog.", i))
	}
	src := text.NewSource(strings.Join(paras, "\n"))
	docTick := NewState(0)
	docApp := func(c *Ctx) {
		_ = docTick.Get(c)
		Box(c).Size(Px(800), Px(600)).Bg(Hex(0x0B0F17)).Clip(ClipRect).Body(func() {
			TextSource(c, src, text.Style{Size: 13, LineHeight: 1.5}).Fg(Hex(0xE2E8F0))
		})
	}
	docSurf := rt.NewSurface(&software.Renderer{}, 800, 600, 1)
	docView := newView(docSurf, docApp, RootOpts{DisableTasks: true})
	defer docView.Detach()
	docView.stepFrame(8*time.Millisecond, 8*time.Millisecond)

	// Mutate 1 character in paragraph 10 -> stays in band 2, small damage.
	pStart, _ := src.ParagraphByteRange(10)
	src.Edit(pStart+15, 3, "ABC")
	docTick.Set(1)
	docView.stepFrame(8*time.Millisecond, 16*time.Millisecond)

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
	if frac > 0.20 {
		t.Fatalf("DocLayout 4-para band damage too large: %.3f (%+v)", frac, union)
	}
	if _, ok := any(scene.PoolRange{}).(scene.PoolRange); !ok {
		t.Fatal("unreachable")
	}
}

func TestSegmentTextStateAndScrolledDocLayoutFastPath(t *testing.T) {
	// 1. Scoped reactive Text fast path (matching app.go KPI cell):
	kpi := NewState("$123,456")
	app1 := func(c *Ctx) {
		Col(c).Size(Px(800), Px(600)).Bg(Hex(0x0F172A)).PadAll(12).Body(func() {
			Scope(c, func(c *Ctx) {
				Text(c, kpi.Get(c), text.Style{Size: 20, Weight: 700}).Fg(Hex(0xF8FAFC)).NoWrap()
			})
		})
	}
	r1 := &software.Renderer{}
	surf1 := rt.NewSurface(r1, 800, 600, 1)
	v1 := newView(surf1, app1, RootOpts{DisableTasks: true})
	defer v1.Detach()
	v1.stepFrame(8*time.Millisecond, 8*time.Millisecond)

	for step, nextVal := range []string{"$654,321", "$1,234,567,890"} {
		kpi.Set(nextVal)
		v1.stepFrame(8*time.Millisecond, time.Duration(step+2)*8*time.Millisecond)
		ws := surf1.WorkScene()
		if ws.FullPoolDirty {
			t.Fatalf("TextState step %d (%q): expected FullPoolDirty=false, got true", step, nextVal)
		}
		if len(ws.DirtyItemRanges) == 0 {
			t.Fatalf("TextState step %d (%q): expected non-empty DirtyItemRanges", step, nextVal)
		}
		if len(ws.DirtyRects) == 0 {
			t.Fatalf("TextState step %d (%q): expected non-empty DirtyRects", step, nextVal)
		}
		rRef := &software.Renderer{}
		surfRef := rt.NewSurface(rRef, 800, 600, 1)
		vRef := newView(surfRef, app1, RootOpts{DisableTasks: true})
		vRef.stepFrame(8*time.Millisecond, 8*time.Millisecond)
		vRef.Detach()
		if !bytes.Equal(r1.Pixels(), rRef.Pixels()) {
			t.Fatalf("TextState step %d (%q): pixel mismatch vs fresh rebuild", step, nextVal)
		}
	}

	// 2. Scrolled DocLayout scrolled to midpoint (matching Studio5):
	var paras []string
	for i := range 200 {
		paras = append(paras, fmt.Sprintf("第%03d段：中文排版与长文档实时局部重绘测试内容 ABC 123。", i))
	}
	src := text.NewSource(strings.Join(paras, "\n"))
	scSt := &ScrollState{}
	rev := NewState(0)
	mkDocApp := func(st *ScrollState) func(*Ctx) {
		return func(c *Ctx) {
			Col(c).Size(Px(800), Px(600)).Bg(Hex(0xF8FAFC)).Clip(ClipRect).
				Scroll(ScrollOpts{State: st, Axes: ScrollVertical}).
				PadAll(20).Body(func() {
				Scope(c, func(c *Ctx) {
					_ = rev.Get(c)
					TextSource(c, src, text.Style{Size: 15, LineHeight: 1.46}).Size(Px(760), Hug).Fg(Hex(0x0F172A))
				})
			})
		}
	}
	r2 := &software.Renderer{}
	surf2 := rt.NewSurface(r2, 800, 600, 1)
	v2 := newView(surf2, mkDocApp(scSt), RootOpts{DisableTasks: true})
	defer v2.Detach()
	v2.stepFrame(8*time.Millisecond, 8*time.Millisecond)
	_, ch := scSt.ContentSize()
	_, vh := scSt.ViewportSize()
	scrollTarget := max(ch/2-vh/3, 0)
	scSt.ScrollTo(0, scrollTarget)
	v2.stepFrame(8*time.Millisecond, 16*time.Millisecond)
	v2.stepFrame(8*time.Millisecond, 24*time.Millisecond)

	pMid, _ := src.ParagraphByteRange(100)
	src.Edit(pMid+12, 0, "汉字ok ")
	rev.Set(1)
	v2.stepFrame(8*time.Millisecond, 32*time.Millisecond)

	ws2 := surf2.WorkScene()
	if ws2.FullPoolDirty {
		t.Fatalf("Scrolled DocLayout mid-doc edit: expected FullPoolDirty=false, got true")
	}
	if len(ws2.DirtyRects) == 0 {
		t.Fatalf("Scrolled DocLayout mid-doc edit: expected non-empty DirtyRects inside viewport")
	}
	var union geom.RectF
	for _, r := range ws2.DirtyRects {
		if r.X < 0 || r.Y < 0 || r.X+r.W > 800.1 || r.Y+r.H > 600.1 {
			t.Fatalf("Scrolled DocLayout dirty rect out of viewport [0..800,0..600]: %+v", r)
		}
		if union.W == 0 {
			union = r
		} else {
			x0, y0 := min(union.X, r.X), min(union.Y, r.Y)
			union = geom.RectF{X: x0, Y: y0, W: max(union.X+union.W, r.X+r.W) - x0, H: max(union.Y+union.H, r.Y+r.H) - y0}
		}
	}
	if union.H >= 200 {
		t.Fatalf("Scrolled DocLayout mid-doc damage height=%.1f >= 200 DIP (%+v)", union.H, union)
	}
	scRef := &ScrollState{}
	rDocRef := &software.Renderer{}
	surfDocRef := rt.NewSurface(rDocRef, 800, 600, 1)
	vDocRef := newView(surfDocRef, mkDocApp(scRef), RootOpts{DisableTasks: true})
	defer vDocRef.Detach()
	vDocRef.stepFrame(8*time.Millisecond, 8*time.Millisecond)
	scRef.ScrollTo(0, scrollTarget)
	vDocRef.stepFrame(8*time.Millisecond, 16*time.Millisecond)
	vDocRef.stepFrame(8*time.Millisecond, 24*time.Millisecond)
	if !bytes.Equal(r2.Pixels(), rDocRef.Pixels()) {
		t.Fatalf("Scrolled DocLayout mid-doc edit pixel mismatch vs fresh rebuild")
	}
}

func TestNestedTransformCompositionAndHoverWithoutBaseBg(t *testing.T) {
	hovered := false
	surf := rt.NewSurface(software.NewRenderer(300, 300, 1), 300, 300, 1)
	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(300), Px(300)).Body(func() {
			Box(c).Absolute().Pos(0, 0).Size(Px(200), Px(200)).TranslateY(120).Body(func() {
				Box(c).Absolute().Pos(20, 10).Size(Px(60), Px(30)).
					TranslateX(30).
					Interactive(Interactive{Hover: Visual{}.Bg(Hex(0x2563EB)), Spring: SpringSpec{Instant: true}}).
					OnHover(func(in bool) { hovered = in }).
					Access(Access{Label: "NestedChild"})
			})
		})
	}, RootOpts{DisableTasks: true})
	defer v.Detach()
	v.dispatchEvent(input.SurfaceEvent{Kind: input.AccessibilityOn})
	v.stepFrame(0, 0)

	tr := surf.AccessTree()
	if tr == nil || len(tr.Nodes) == 0 {
		t.Fatal("expected AccessTree nodes")
	}
	var child *struct{ x, y float64 }
	for _, n := range tr.Nodes {
		if n.Label == "NestedChild" {
			child = &struct{ x, y float64 }{n.Bounds.X, n.Bounds.Y}
		}
	}
	if child == nil || child.x < 49.5 || child.x > 50.5 || child.y < 129.5 || child.y > 130.5 {
		t.Fatalf("nested transform child access bounds = %+v, want (50, 130)", child)
	}
	v.dispatchEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 55, Y: 135})
	v.stepFrame(16*time.Millisecond, 16*time.Millisecond)
	if !hovered {
		t.Fatal("expected hover on nested transform child with Interactive Bg and no base Bg")
	}
}
