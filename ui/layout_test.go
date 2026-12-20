package ui

import (
	"fmt"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/os/input"
)

type customGrid2Col struct{}

func (customGrid2Col) Measure(lc *LayoutCtx, avail Constraints) Size2D {
	maxH := float32(0)
	childAvail := Constraints{MaxW: avail.MaxW / 2, MaxH: avail.MaxH}
	n := lc.ChildCount()
	for i := range n {
		sz := lc.MeasureChild(i, childAvail)
		maxH = max(maxH, sz.H)
	}
	return Size2D{W: avail.MaxW, H: maxH * float32((n+1)/2)}
}

func (customGrid2Col) Arrange(lc *LayoutCtx, final Size2D) {
	half := final.W / 2
	for i := range lc.ChildCount() {
		col, row := i%2, i/2
		lc.PlaceChild(i, float32(col)*half, float32(row)*40, half, 40)
	}
}

func TestLayoutFlexGridWrapIntrinsicOverlayRTLAndCustom(t *testing.T) {
	surf := rt.NewSurface(nil, 800, 600, 1)
	var rowA, rowB, gridItem, aspectBox, customBox, rtlBox, floatBox *Ref

	v := newView(surf, func(c *Ctx) {
		rowA, rowB = Use[Ref](c), Use[Ref](c)
		gridItem, aspectBox = Use[Ref](c), Use[Ref](c)
		customBox, rtlBox, floatBox = Use[Ref](c), Use[Ref](c), Use[Ref](c)

		Col(c).Size(Px(800), Px(600)).Body(func() {
			// Flex row + Grow/Fill + Min/Max.
			Row(c).Size(Px(400), Px(50)).Gap(10).Body(func() {
				Box(c).Ref(rowA).Size(Px(100), Fill)
				Box(c).Ref(rowB).Size(Fill, Fill).MinW(Px(120)).MaxW(Px(300))
			})
			// Grid 2-column TrackFr + span.
			Grid(c).W(Px(400)).GridCols(TrackFr(1), TrackFr(3)).GridAutoRows(TrackFixed(40)).Body(func() {
				Box(c).Ref(gridItem).GridPlacement(2, 1, 1, 1)
			})
			// AspectRatio 16:9 from fixed width.
			Box(c).Ref(aspectBox).W(Px(160)).Aspect(16.0 / 9.0)
			// CustomLayout.
			Custom(c, customGrid2Col{}).Ref(customBox).W(Px(200)).Body(func() {
				Box(c).Size(Fill, Px(40))
				Box(c).Size(Fill, Px(40))
			})
			// RTL row flipping start -> right edge.
			Row(c).Dir(DirRTL).Size(Px(300), Px(30)).Body(func() {
				Box(c).Ref(rtlBox).Size(Px(80), Px(30))
			})
			// Explicit float / inset overlay.
			Box(c).Ref(floatBox).Absolute().Pos(123, 234).Size(Px(50), Px(25))
		})
	}, RootOpts{DisableTasks: true})

	v.rebuildFrame()

	ra, _ := rowA.Bounds()
	rb, _ := rowB.Bounds()
	if ra.W != 100 || rb.X != 110 || rb.W != 290 {
		t.Fatalf("flex mismatch: rowA=%+v rowB=%+v", ra, rb)
	}
	gi, _ := gridItem.Bounds()
	if gi.X != 100 || gi.W != 300 || gi.H != 40 {
		t.Fatalf("grid mismatch: got %+v, want X=100 W=300 H=40", gi)
	}
	ab, _ := aspectBox.Bounds()
	if ab.W != 160 || ab.H != 90 {
		t.Fatalf("aspect mismatch: got %+v, want 160x90", ab)
	}
	cb, _ := customBox.Bounds()
	if cb.W != 200 || cb.H != 40 {
		t.Fatalf("custom mismatch: got %+v, want 200x40", cb)
	}
	rtlb, _ := rtlBox.Bounds()
	if rtlb.X != 220 || rtlb.W != 80 {
		t.Fatalf("RTL mismatch: got %+v, want X=220 W=80", rtlb)
	}
	fb, _ := floatBox.Bounds()
	if fb.X != 123 || fb.Y != 234 {
		t.Fatalf("float mismatch: got %+v, want (123,234)", fb)
	}
}

func TestRefContentBounds(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 300, 1)
	asymRef, rtlRef := &Ref{}, &Ref{}
	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Body(func() {
			Box(c).Ref(asymRef).Size(Px(200), Px(60)).
				PadTRBL(4, 6, 8, 14).
				Border(Stroke(2, Hex(0x333333)))
			Box(c).Ref(rtlRef).Dir(DirRTL).Size(Px(100), Px(40)).
				PadStart(20).PadEnd(4)
		})
	}, RootOpts{DisableTasks: true})

	v.rebuildFrame()

	cb, ok := asymRef.ContentBounds()
	if !ok {
		t.Fatal("expected asymRef.ContentBounds() ok=true")
	}
	// Border is center-aligned by default? Check exact inset against Bounds:
	// Stroke(2, ...) defaults to StrokeInside (inward factor 1.0), so insets = pad + 2 on all sides.
	b, _ := asymRef.Bounds()
	wantX, wantY := b.X+16, b.Y+6
	wantW, wantH := 200.0-16-8, 60.0-6-10
	if cb.X != wantX || cb.Y != wantY || cb.W != wantW || cb.H != wantH {
		t.Fatalf("asym ContentBounds = %+v, want {X:%.1f Y:%.1f W:%.1f H:%.1f}", cb, wantX, wantY, wantW, wantH)
	}

	rcb, ok := rtlRef.ContentBounds()
	if !ok {
		t.Fatal("expected rtlRef.ContentBounds() ok=true")
	}
	rb, _ := rtlRef.Bounds()
	// In DirRTL, PadStart(20) -> Right=20, PadEnd(4) -> Left=4.
	if rcb.X != rb.X+4 || rcb.W != 76 || rcb.Y != rb.Y || rcb.H != 40 {
		t.Fatalf("rtl ContentBounds = %+v, want X=%.1f Y=%.1f W=76 H=40", rcb, rb.X+4, rb.Y)
	}
}

func TestClipWindowLayoutDeferralAndScrollRealization(t *testing.T) {
	surf := rt.NewSurface(nil, 400, 300, 1)
	ss := &ScrollState{}
	row0, rowMid, rowFar := &Ref{}, &Ref{}, &Ref{}
	txtMid, txtFar := &Ref{}, &Ref{}

	v := newView(surf, func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Scroll(ScrollOpts{State: ss, Axes: ScrollVertical}).Body(func() {
			for i := range 2000 {
				h := Row(c).Size(Fill, Px(30))
				switch i {
				case 0:
					h.Ref(row0)
				case 1000:
					h.Ref(rowMid)
				case 1950:
					h.Ref(rowFar)
				}
				h.Body(func() {
					th := Text(c, fmt.Sprintf("Row-%04d", i))
					if i == 1000 {
						th.Ref(txtMid)
					} else if i == 1950 {
						th.Ref(txtFar)
					}
				})
			}
		})
	}, RootOpts{DisableTasks: true})

	v.rebuildFrame()

	r0ID, midID, farID := row0.nodeID(), rowMid.nodeID(), rowFar.nodeID()
	tMidID, tFarID := txtMid.nodeID(), txtFar.nodeID()
	if v.hdr(r0ID).Flags&nodeFlagDeferredLayout != 0 {
		t.Fatalf("row0 should not be deferred initially")
	}
	if v.hdr(midID).Flags&nodeFlagDeferredLayout == 0 {
		t.Fatalf("row1000 should be deferred initially when scrollY=0")
	}
	if tx := v.nodeText(tMidID); tx == nil || tx.layout != nil {
		t.Fatalf("offscreen row1000 text should not be shaped before realization")
	}

	// Scrolling near row 1000 (y = 30000) must realize row1000 and defer row0.
	ss.ScrollTo(0, 30000)
	if _, err := v.stepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}
	if v.hdr(midID).Flags&nodeFlagDeferredLayout != 0 {
		t.Fatalf("row1000 should be realized after scrolling to y=30000")
	}
	if tx := v.nodeText(tMidID); tx == nil || tx.layout == nil {
		t.Fatalf("row1000 text should be shaped after realization")
	}
	if v.hdr(r0ID).Flags&nodeFlagDeferredLayout == 0 {
		t.Fatalf("row0 should be deferred after scrolling far past top overscan")
	}

	// Ref.Bounds on a still-deferred row must realize its subtree on demand.
	if v.hdr(farID).Flags&nodeFlagDeferredLayout == 0 {
		t.Fatalf("row1950 expected deferred before Bounds() query")
	}
	fb, ok := rowFar.Bounds()
	if !ok || fb.H != 30 {
		t.Fatalf("row1950 Bounds() = %+v ok=%v, want H=30", fb, ok)
	}
	if v.hdr(farID).Flags&nodeFlagDeferredLayout != 0 {
		t.Fatalf("row1950 should clear deferred flag after Bounds()")
	}
	if tx := v.nodeText(tFarID); tx == nil || tx.layout == nil {
		t.Fatalf("row1950 text should be shaped after Bounds() realization")
	}

	// Local relayout inside a Scope inside Scroll must preserve offscreen deferral.
	rev := NewState(0)
	var rows [1000]int
	for i := range rows {
		rows[i] = i
	}
	txtOff := &Ref{}
	v2 := newView(rt.NewSurface(nil, 400, 300, 1), func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Scroll(ScrollOpts{Axes: ScrollVertical}).Body(func() {
			Scope(c, func(c *Ctx) {
				off := rev.Get(c)
				Col(c).Size(Fill, Hug).Body(func() {
					for i := range rows {
						idx := (i + off) % len(rows)
						Row(c).Size(Fill, Px(30)).Body(func() {
							th := Text(c, fmt.Sprintf("Item-%04d", idx))
							if idx == 900 {
								th.Ref(txtOff)
							}
						})
					}
				})
			})
		})
	}, RootOpts{DisableTasks: true})
	v2.rebuildFrame()
	rev.Set(1)
	v2.rebuildFrame()
	offID := txtOff.nodeID()
	if offID == 0 {
		t.Fatalf("expected txtOff bound after scope reorder")
	}
	if tx := v2.nodeText(offID); tx == nil || tx.layout != nil {
		t.Fatalf("local relayout inside Scroll must not eagerly shape offscreen row 900")
	}
}

func TestFloatAndEffectiveAxisIgnoreTransparentEmptySiblingScope(t *testing.T) {
	var bandRef, closeRef *Ref
	v := newView(rt.NewSurface(nil, 520, 80, 1), func(c *Ctx) {
		Col(c).Fill().Body(func() {
			Box(c).H(Px(60)).W(Fill).Bg(Hex(0x111827))
			Scope(c, func(c *Ctx) {
				bandRef = Use[Ref](c)
				Row(c).Ref(bandRef).Absolute().InsetTop(0).InsetLeft(0).InsetRight(0).H(Px(40)).
					Align(AlignStart, AlignCenter).
					Body(func() {
						Box(c).Size(Px(24), Px(24))
						Box(c).W(Flex(1))
						closeRef = Use[Ref](c)
						Box(c).Ref(closeRef).Size(Px(24), Px(24))
					})
				Scope(c, func(c *Ctx) {})
			})
		})
	}, RootOpts{DisableTasks: true})
	v.rebuildFrame()

	bandB, ok1 := bandRef.Bounds()
	closeB, ok2 := closeRef.Bounds()
	if !ok1 || !ok2 {
		t.Fatalf("expected live bounds: band=%v close=%v", ok1, ok2)
	}
	if bandB.Y != 0 || bandB.X != 0 || bandB.W != 520 || bandB.H != 40 {
		t.Fatalf("floating band bounds = %+v, want {0 0 520 40}", bandB)
	}
	if closeB.X < 495 || closeB.X+closeB.W != 520 {
		t.Fatalf("close box bounds = %+v, want flush at x=496..520", closeB)
	}
}

func TestLayoutWrapFlexMinWidthSingleAndWrapped(t *testing.T) {
	run := func(width float32) (labelB, ctrlB geom.RectF) {
		var lRef, cRef *Ref
		v := newView(rt.NewSurface(nil, width, 200, 1), func(c *Ctx) {
			Col(c).W(Px(width)).Body(func() {
				Wrap(c).W(Pct(1)).Gap(12).Align(AlignStart, AlignCenter).Body(func() {
					lRef = Use[Ref](c)
					Col(c).Ref(lRef).W(Flex(1)).MinW(Px(180)).MaxW(Pct(1)).Body(func() {
						Text(c, "A reasonably long setting description that would exceed 400 pixels unconstrained", TextStyle{Size: 13})
					})
					cRef = Use[Ref](c)
					Box(c).Ref(cRef).Size(Px(44), Px(24))
				})
			})
		}, RootOpts{DisableTasks: true})
		v.rebuildFrame()
		labelB, _ = lRef.Bounds()
		ctrlB, _ = cRef.Bounds()
		return labelB, ctrlB
	}

	// Wide container (560px >= 180 + 12 + 44): stays on one line, flex label fills remaining width (504px), control flush right.
	wideL, wideC := run(560)
	if wideC.X < 510 || wideC.Y > wideL.Y+wideL.H {
		t.Fatalf("wide wrap should stay on 1 line: label=%+v ctrl=%+v", wideL, wideC)
	}
	if wideL.W < 495 || wideL.W > 510 {
		t.Fatalf("wide flex label width = %v, want ~504", wideL.W)
	}

	// Narrow container (210px < 180 + 12 + 44): wraps control onto second line.
	narL, narC := run(210)
	if narC.Y < narL.Y+narL.H+7 {
		t.Fatalf("narrow wrap should place control on second line: label=%+v ctrl=%+v", narL, narC)
	}
}

func TestLayoutLinearMinSizeAlignment(t *testing.T) {
	var rowCenterBadge, rowCenterIcon Ref
	var colCenterBadge, colCenterIcon Ref
	var rowCrossMin, rowCrossIcon Ref
	var rowEndBadge, rowEndIcon Ref
	var rowPadBadge, rowPadIcon Ref

	v := newView(rt.NewSurface(nil, 400, 200, 1), func(c *Ctx) {
		Col(c).Fill().Body(func() {
			// 1. Hugging Row with MinW + Align(Center, Center) (circular icon badge)
			Row(c).Ref(&rowCenterBadge).H(Px(16)).MinW(Px(16)).Align(AlignCenter, AlignCenter).Body(func() {
				Box(c).Ref(&rowCenterIcon).Size(Px(10), Px(10))
			})
			// 2. Hugging Col with MinH + Align(Center, Center)
			Col(c).Ref(&colCenterBadge).W(Px(16)).MinH(Px(16)).Align(AlignCenter, AlignCenter).Body(func() {
				Box(c).Ref(&colCenterIcon).Size(Px(10), Px(10))
			})
			// 3. Fixed-W Row with hugging cross axis + MinH + Align(Center, Center)
			Row(c).Ref(&rowCrossMin).W(Px(40)).MinH(Px(20)).Align(AlignCenter, AlignCenter).Body(func() {
				Box(c).Ref(&rowCrossIcon).Size(Px(10), Px(10))
			})
			// 4. Hugging Row with MinW + Justify(End)
			Row(c).Ref(&rowEndBadge).H(Px(16)).MinW(Px(40)).Align(AlignEnd, AlignCenter).Body(func() {
				Box(c).Ref(&rowEndIcon).Size(Px(10), Px(10))
			})
			// 5. Hugging Row with MinW + PadXY + Align(Center, Center)
			Row(c).Ref(&rowPadBadge).H(Px(20)).MinW(Px(40)).PadXY(4, 0).Align(AlignCenter, AlignCenter).Body(func() {
				Box(c).Ref(&rowPadIcon).Size(Px(10), Px(10))
			})
		})
	}, RootOpts{DisableTasks: true})
	v.rebuildFrame()

	checkRel := func(name string, parent, child *Ref, wantW, wantH, wantDX, wantDY float64) {
		t.Helper()
		pb, okP := parent.Bounds()
		cb, okC := child.Bounds()
		if !okP || !okC {
			t.Fatalf("%s: missing bounds parent=%v child=%v", name, okP, okC)
		}
		dx, dy := cb.X-pb.X, cb.Y-pb.Y
		if pb.W != wantW || pb.H != wantH || dx != wantDX || dy != wantDY {
			t.Fatalf("%s: parent=%+v child=%+v rel=(%v,%v), want parent=(%v,%v) rel=(%v,%v)",
				name, pb, cb, dx, dy, wantW, wantH, wantDX, wantDY)
		}
	}

	checkRel("row-minW-center", &rowCenterBadge, &rowCenterIcon, 16, 16, 3, 3)
	checkRel("col-minH-center", &colCenterBadge, &colCenterIcon, 16, 16, 3, 3)
	checkRel("row-minH-cross-center", &rowCrossMin, &rowCrossIcon, 40, 20, 15, 5)
	checkRel("row-minW-end", &rowEndBadge, &rowEndIcon, 40, 16, 30, 3)
	checkRel("row-minW-pad-center", &rowPadBadge, &rowPadIcon, 40, 20, 15, 5)
}

var _ = geom.RectF{}
var _ = input.DirtyLayout
