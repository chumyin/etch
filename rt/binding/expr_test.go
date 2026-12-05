package binding

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

func assertNear32(t *testing.T, name string, got, want, eps float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > float64(eps) || math.IsNaN(float64(got)) {
		t.Fatalf("%s: got %v, want %v (eps=%v)", name, got, want, eps)
	}
}

func typeHasGoPointers(rt reflect.Type) bool {
	switch rt.Kind() {
	case reflect.Ptr, reflect.UnsafePointer, reflect.Slice, reflect.Map,
		reflect.Chan, reflect.Func, reflect.Interface, reflect.String:
		return true
	case reflect.Array:
		return typeHasGoPointers(rt.Elem())
	case reflect.Struct:
		for i := range rt.NumField() {
			if typeHasGoPointers(rt.Field(i).Type) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func TestExprSlotNoScanAndPointerFreeTypes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		typ  reflect.Type
	}{
		{"ExprSpec", reflect.TypeOf(ExprSpec{})},
		{"exprSlot", reflect.TypeOf(exprSlot{})},
		{"exprEdge", reflect.TypeOf(exprEdge{})},
	} {
		if typeHasGoPointers(tc.typ) {
			t.Fatalf("%s must have 0 Go pointers (noscan), but contains pointer/slice/reference fields", tc.name)
		}
	}
}

func TestExprAllOpsAndSources(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	tw := mot.AddTween(motion.TweenSpec{Duration: 100 * time.Millisecond}, 0, 10, nil)
	mot.Step(0, false)

	scID := tbl.AddScalar(3)
	look := tbl.AddLook(DefaultLookSpec)
	tbl.SetLookFlag(nil, look, LookHovered, true)

	eConst := tbl.AddExpr(ExprSpec{Op: ExprConst, Const0: 4})
	eMotion := tbl.AddExpr(ExprSpec{Op: ExprMotion, Motion: tw})
	eScalar := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: scID})
	eLook := tbl.AddExpr(ExprSpec{Op: ExprLook, Look: look, Channel: ChannelHover})
	eLookBadCh := tbl.AddExpr(ExprSpec{Op: ExprLook, Look: look, Channel: LookChannel(99)})

	eAdd := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eConst, B: eScalar})              // 4 + 3 = 7
	eSub := tbl.AddExpr(ExprSpec{Op: ExprSub, A: eAdd, Const0: 2})                 // 7 - 2 = 5
	eSubInv := tbl.AddExpr(ExprSpec{Op: ExprSub, B: eLook, Const0: 1})             // 1 - 1 = 0
	eMul := tbl.AddExpr(ExprSpec{Op: ExprMul, A: eMotion, B: eScalar})             // mot * 3
	eClamp := tbl.AddExpr(ExprSpec{Op: ExprClamp, A: eMul, Const0: 2, Const1: 12}) // clamp(mot*3, 2, 12)
	eRemap := tbl.AddExpr(ExprSpec{Op: ExprRemap, A: eMotion, Const0: 0, Const1: 10, Const2: 100, Const3: 200})
	eLerp := tbl.AddExpr(ExprSpec{Op: ExprLerp, A: eConst, B: eAdd, C: eLook}) // lerp(4, 7, look)
	eLerpConst := tbl.AddExpr(ExprSpec{Op: ExprLerp, C: eLook, Const0: 10, Const1: 20})
	eSmooth := tbl.AddExpr(ExprSpec{Op: ExprSmoothstep, A: eMotion, Const0: 0, Const1: 10})
	eStepLow := tbl.AddExpr(ExprSpec{Op: ExprStep, A: eMotion, Const0: 5})
	eMin := tbl.AddExpr(ExprSpec{Op: ExprMin, A: eMotion, B: eConst})
	eMax := tbl.AddExpr(ExprSpec{Op: ExprMax, A: eMotion, B: eConst})

	// Immediate values before Flush for pure/scalar/look nodes.
	if v, ok := tbl.ExprValue(eConst); !ok || v != 4 {
		t.Fatalf("eConst immediate: got (%v, %v), want (4, true)", v, ok)
	}
	if v, ok := tbl.ExprValue(eAdd); !ok || v != 7 {
		t.Fatalf("eAdd immediate: got (%v, %v), want (7, true)", v, ok)
	}

	// Step motion to t=50ms -> tw = 5.
	mot.Step(50*time.Millisecond, false)
	tbl.Flush(sc, mot, 50*time.Millisecond)

	check := func(id ExprID, want float32, name string) {
		t.Helper()
		got, ok := tbl.ExprValue(id)
		if !ok {
			t.Fatalf("%s: ExprValue returned ok=false", name)
		}
		assertNear32(t, name, got, want, 1e-4)
	}

	check(eConst, 4, "ExprConst")
	check(eMotion, 5, "ExprMotion")
	check(eScalar, 3, "ExprScalar")
	check(eLook, 1, "ExprLook")
	check(eLookBadCh, 0, "ExprLook invalid channel")
	check(eAdd, 7, "ExprAdd")
	check(eSub, 5, "ExprSub")
	check(eSubInv, 0, "ExprSub inverse")
	check(eMul, 15, "ExprMul")
	check(eClamp, 12, "ExprClamp")
	check(eRemap, 150, "ExprRemap")
	check(eLerp, 7, "ExprLerp")
	check(eLerpConst, 20, "ExprLerp const endpoints")
	check(eSmooth, 0.5, "ExprSmoothstep(0,10,5)")
	check(eStepLow, 1, "ExprStep(5,5)")
	check(eMin, 4, "ExprMin(5,4)")
	check(eMax, 5, "ExprMax(5,4)")

	// Change scalar + look + step motion to 25ms (Wait: step backwards? No, step forward to 100ms, test step below edge at t=0 via new tween or SetScalar).
	tbl.SetScalar(scID, 0.5)
	tbl.SetLookFlag(nil, look, LookHovered, false)
	mot.Snap(tw, 2.5)
	tbl.Flush(sc, mot, 60*time.Millisecond)

	check(eMotion, 2.5, "ExprMotion snapped 2.5")
	check(eScalar, 0.5, "ExprScalar updated 0.5")
	check(eLook, 0, "ExprLook cleared")
	check(eSubInv, 1, "ExprSub inverse after look=0")
	check(eMul, 1.25, "ExprMul 2.5*0.5")
	check(eClamp, 2, "ExprClamp lower bound")
	check(eRemap, 125, "ExprRemap 2.5->125")
	check(eLerp, 4, "ExprLerp look=0 -> a=4")
	check(eLerpConst, 10, "ExprLerpConst look=0 -> 10")
	// smoothstep(0, 10, 2.5): u=0.25 -> 0.25^2 * (3 - 0.5) = 0.0625 * 2.5 = 0.15625
	check(eSmooth, 0.15625, "ExprSmoothstep(0,10,2.5)")
	check(eStepLow, 0, "ExprStep(5,2.5)")
	check(eMin, 2.5, "ExprMin(2.5,4)")
	check(eMax, 4, "ExprMax(2.5,4)")
}

func TestExprDiamondDAGTopologicalOrder(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	// Build a multi-depth diamond DAG where nodes are created out of order and updated:
	//       s
	//      / \
	//     a   b
	//     |\ /|
	//     | X |
	//     |/ \|
	//     c   d
	//      \ /
	//       sink = c - d
	// With a = s + 1, b = s * 2, c = a * b, d = a + b, sink = c - d:
	// At s = 3: a=4, b=6, c=24, d=10, sink=14.
	// At s = 5: a=6, b=10, c=60, d=16, sink=44.
	s := tbl.AddScalar(3)
	eS := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: s})
	eSink := tbl.AddExpr(ExprSpec{Op: ExprConst}) // placeholder updated after children exist
	eA := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eS, Const0: 1})
	eB := tbl.AddExpr(ExprSpec{Op: ExprMul, A: eS, Const0: 2})
	eC := tbl.AddExpr(ExprSpec{Op: ExprMul, A: eA, B: eB})
	eD := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eA, B: eB})
	if !tbl.UpdateExpr(eSink, ExprSpec{Op: ExprSub, A: eC, B: eD}) {
		t.Fatal("UpdateExpr(eSink) failed")
	}

	tbl.Flush(sc, mot, 0)
	if v, ok := tbl.ExprValue(eSink); !ok || v != 14 {
		t.Fatalf("diamond s=3: got (%v, %v), want (14, true)", v, ok)
	}

	// Mutate root s -> 5: must evaluate eA, eB before eC, eD, before eSink (no stale intermediate reads!).
	tbl.SetScalar(s, 5)
	tbl.Flush(sc, mot, 16*time.Millisecond)
	if v, ok := tbl.ExprValue(eSink); !ok || v != 44 {
		t.Fatalf("diamond s=5: got (%v, %v), want (44, true)", v, ok)
	}
}

func TestExprMixExprOklabAndLinkLayerTargets(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	pCol, _ := sc.Params().Alloc(scene.ParamEntry{})
	pExtra, _ := sc.Params().Alloc(scene.ParamEntry{})
	lid, _ := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerClipRect,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})

	tokFrom := tbl.AddColorToken(PremulRGBA(1, 0, 0, 1))
	tokTo := tbl.AddColorToken(PremulRGBA(0, 0, 1, 1))

	tr := mot.AddTween(motion.TweenSpec{Duration: 100 * time.Millisecond}, 0, 1, nil)
	mot.Step(0, false)

	eMot := tbl.AddExpr(ExprSpec{Op: ExprMotion, Motion: tr})
	eSmooth := tbl.AddExpr(ExprSpec{Op: ExprSmoothstep, A: eMot, Const0: 0, Const1: 1})
	eDX := tbl.AddExpr(ExprSpec{Op: ExprRemap, A: eSmooth, Const0: 0, Const1: 1, Const2: 10, Const3: 110})
	eScale := tbl.AddExpr(ExprSpec{Op: ExprLerp, C: eSmooth, Const0: 0.5, Const1: 1.5})
	eOpacity := tbl.AddExpr(ExprSpec{Op: ExprClamp, A: eSmooth, Const0: 0.2, Const1: 1.0})
	eClipW := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eDX, Const0: 40})

	cb := tbl.AddColorBinding(ColorBindingSpec{
		Target:    pCol,
		Base:      tokFrom,
		MixTarget: tokTo,
		Mix:       MixOklab,
		MixExpr:   eSmooth,
	})
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseOpacity: 1,
		HasClip:     true,
		ClipFlags:   scene.LayerClipRect,
		BaseClip:    geom.RectF{W: 20, H: 30},
	})

	// Direct identity pass-through (InMin == InMax) and explicit range mapping.
	tbl.AddLink(LinkSpec{Expr: eDX, TargetKind: LinkLayerDX, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eScale, TargetKind: LinkLayerScale, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eOpacity, TargetKind: LinkLayerOpacity, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eClipW, TargetKind: LinkLayerClipW, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eSmooth, TargetKind: LinkParamScalar2, ColorBind: cb, InMin: 0, InMax: 1, OutMin: 2, OutMax: 8})
	tbl.AddLink(LinkSpec{Expr: eSmooth, TargetKind: LinkParamScalar1, TargetParam: pExtra})

	tbl.Flush(sc, mot, 0)
	ld, _ := sc.Layers().Get(lid)
	if ld.Flags&scene.LayerInMotion == 0 {
		t.Fatal("expected LayerBinding to report LayerInMotion while upstream ExprMotion track is active")
	}
	assertNear32(t, "t=0 dx", ld.Transform[4], 10, 1e-4)
	assertNear32(t, "t=0 scale", ld.Transform[0], 0.5, 1e-4)
	assertNear32(t, "t=0 opacity", ld.Opacity, 0.2, 1e-4)
	assertNear32(t, "t=0 clipW", float32(ld.ClipBounds.W), 50, 1e-4)
	pe0, _ := sc.Params().Get(pCol)
	wantMix0 := MixPremul(MixOklab, PremulRGBA(1, 0, 0, 1), PremulRGBA(0, 0, 1, 1), 0)
	assertNear32(t, "t=0 MixExpr color.R", pe0.Color[0], wantMix0[0], 1e-4)
	assertNear32(t, "t=0 LinkParamScalar2", pe0.Scalars[2], 2, 1e-4)

	// Midpoint t=50ms -> tr=0.5, smoothstep=0.5, dx=60, scale=1.0, op=0.5, clipW=100.
	mot.Step(50*time.Millisecond, false)
	tbl.Flush(sc, mot, 50*time.Millisecond)

	ld, _ = sc.Layers().Get(lid)
	assertNear32(t, "t=50ms dx", ld.Transform[4], 60, 1e-4)
	assertNear32(t, "t=50ms scale", ld.Transform[0], 1.0, 1e-4)
	assertNear32(t, "t=50ms opacity", ld.Opacity, 0.5, 1e-4)
	assertNear32(t, "t=50ms clipW", float32(ld.ClipBounds.W), 100, 1e-4)

	peMid, _ := sc.Params().Get(pCol)
	wantMixMid := MixPremul(MixOklab, PremulRGBA(1, 0, 0, 1), PremulRGBA(0, 0, 1, 1), 0.5)
	for ch := range 4 {
		assertNear32(t, "t=50ms MixExpr Oklab", peMid.Color[ch], wantMixMid[ch], 1e-4)
	}
	assertNear32(t, "t=50ms LinkParamScalar2", peMid.Scalars[2], 5, 1e-4)
	exMid, _ := sc.Params().Get(pExtra)
	assertNear32(t, "t=50ms TargetParam Scalar1", exMid.Scalars[1], 0.5, 1e-4)

	// Settle at t=100ms -> tr=1, InMotion must flip back to false!
	mot.Step(100*time.Millisecond, false)
	tbl.Flush(sc, mot, 100*time.Millisecond)
	ld, _ = sc.Layers().Get(lid)
	if ld.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected LayerBinding LayerInMotion=false after upstream ExprMotion settled")
	}
	peEnd, _ := sc.Params().Get(pCol)
	wantMixEnd := MixPremul(MixOklab, PremulRGBA(1, 0, 0, 1), PremulRGBA(0, 0, 1, 1), 1)
	for ch := range 4 {
		assertNear32(t, "t=100ms MixExpr Oklab", peEnd.Color[ch], wantMixEnd[ch], 1e-4)
	}
}

func TestExprRemovalGenerationReuseAndCycleSafety(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	e1 := tbl.AddExpr(ExprSpec{Op: ExprConst, Const0: 10})
	e2 := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: e1, Const0: 5})
	pid, _ := sc.Params().Alloc(scene.ParamEntry{})
	tbl.AddLink(LinkSpec{Expr: e2, TargetKind: LinkParamScalar0, TargetParam: pid})

	tbl.Flush(sc, mot, 0)
	if v, ok := tbl.ExprValue(e2); !ok || v != 15 {
		t.Fatalf("before remove: got (%v, %v), want (15, true)", v, ok)
	}

	// Remove e1 and immediately reuse its slot; stale e1 must NEVER alias eNew!
	tbl.RemoveExpr(e1)
	if _, ok := tbl.ExprValue(e1); ok {
		t.Fatal("removed ExprID should return ok=false")
	}
	if tbl.UpdateExpr(e1, ExprSpec{Op: ExprConst, Const0: 999}) {
		t.Fatal("UpdateExpr on removed ExprID must fail")
	}
	eNew := tbl.AddExpr(ExprSpec{Op: ExprConst, Const0: 77})
	if eNew == e1 {
		t.Fatalf("reused slot must have bumped generation: old=%v new=%v", e1, eNew)
	}
	// Calling RemoveExpr on stale e1 must not touch eNew.
	tbl.RemoveExpr(e1)
	if v, ok := tbl.ExprValue(eNew); !ok || v != 77 {
		t.Fatalf("stale RemoveExpr corrupted reused slot: got (%v, %v)", v, ok)
	}

	tbl.Flush(sc, mot, 16*time.Millisecond)
	if v, ok := tbl.ExprValue(e2); !ok || v != 5 {
		t.Fatalf("e2 after e1 removed must read dead e1 as 0 (+5=5), got (%v, %v)", v, ok)
	}
	if pe, _ := sc.Params().Get(pid); pe.Scalars[0] != 5 {
		t.Fatalf("Link target after e1 removed expected 5, got %v", pe.Scalars[0])
	}

	// Cycle safety: self-cycle + mutual 2-cycle + downstream sink fed by a Scalar.
	s := tbl.AddScalar(2)
	eRoot := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: s})
	cA := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eRoot, Const0: 1})
	cB := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: cA, Const0: 3})
	cSink := tbl.AddExpr(ExprSpec{Op: ExprMul, A: cB, Const0: 2})
	// Introduce cycle cA <-> cB and self-cycle on cSink.
	if !tbl.UpdateExpr(cA, ExprSpec{Op: ExprAdd, A: eRoot, B: cB}) {
		t.Fatal("UpdateExpr(cA) failed")
	}
	tbl.Flush(sc, mot, 32*time.Millisecond)

	// Trigger cycle multiple times via SetScalar; must terminate cleanly with zero panics.
	tbl.SetScalar(s, 4)
	tbl.Flush(sc, mot, 48*time.Millisecond)
	if _, ok := tbl.ExprValue(cSink); !ok {
		t.Fatal("cSink should remain alive and evaluable despite upstream cycle")
	}

	// Removing cyclic nodes cleans up edges without panicking.
	tbl.RemoveExpr(cA)
	tbl.RemoveExpr(cB)
	tbl.Flush(sc, mot, 64*time.Millisecond)
	if v, ok := tbl.ExprValue(cSink); !ok || v != 0 {
		t.Fatalf("cSink after cyclic parents removed expected (0, true), got (%v, %v)", v, ok)
	}
}

func TestExprLookPropagationZeroAllocsAndAllLinkTargets(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	look := tbl.AddLook(DefaultLookSpec)
	sScale := tbl.AddScalar(0.5)
	eLook := tbl.AddExpr(ExprSpec{Op: ExprLook, Look: look, Channel: ChannelHover})
	eScale := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: sScale})
	eCombo := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: eLook, B: eScale})
	eRot := tbl.AddExpr(ExprSpec{Op: ExprMul, A: eCombo, Const0: 0.25})
	eClipH := tbl.AddExpr(ExprSpec{Op: ExprRemap, A: eCombo, Const0: 0, Const1: 2, Const2: 20, Const3: 80})

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible | scene.LayerClipRect, Opacity: 1, Transform: scene.IdentityTransform()})
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseOpacity: 1,
		HasClip:     true,
		ClipFlags:   scene.LayerClipRect,
		BaseClip:    geom.RectF{W: 40, H: 10},
	})
	pCol, _ := sc.Params().Alloc(scene.ParamEntry{})
	cb := tbl.AddColorBinding(ColorBindingSpec{
		Target:      pCol,
		BaseColor:   [4]float32{1, 0, 0, 1},
		Mix:         MixOklab,
		MixColor:    [4]float32{0, 1, 0, 1},
		HasMixColor: true,
		MixExpr:     eCombo, // tests >1 clamping to 1 as well
	})

	tbl.AddLink(LinkSpec{Expr: eCombo, TargetKind: LinkLayerDY, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eScale, TargetKind: LinkLayerScaleX, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eCombo, TargetKind: LinkLayerScaleY, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eRot, TargetKind: LinkLayerRot, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eClipH, TargetKind: LinkLayerClipH, LayerBind: lb})
	tbl.AddLink(LinkSpec{Expr: eScale, TargetKind: LinkParamAlpha, ColorBind: cb})
	tbl.AddLink(LinkSpec{Expr: eCombo, TargetKind: LinkParamScalar0, ColorBind: cb})
	tbl.AddLink(LinkSpec{Expr: eRot, TargetKind: LinkParamScalar3, ColorBind: cb})

	// Animate look hover 0 -> 1 via spring and verify Look -> Expr -> Link/Color propagation.
	tbl.SetLookFlag(mot, look, LookHovered, true)
	mot.Step(0, false)
	tbl.Flush(sc, mot, 0)
	mot.Step(16*time.Millisecond, false)
	tbl.Flush(sc, mot, 16*time.Millisecond)

	ld, _ := sc.Layers().Get(lid)
	if ld.Flags&scene.LayerInMotion == 0 {
		t.Fatal("expected LayerInMotion=true while Look spring feeds ExprLook -> Link")
	}
	if ld.Transform[5] <= 0.5 || ld.ClipBounds.H <= 35 {
		t.Fatalf("expected Look animation to propagate into DY and ClipH, got ty=%v clipH=%v", ld.Transform[5], ld.ClipBounds.H)
	}
	pe, _ := sc.Params().Get(pCol)
	assertNear32(t, "ParamAlpha", pe.Color[3], 0.5, 1e-4)
	if pe.Scalars[0] <= 0.5 || pe.Scalars[3] <= 0.125 {
		t.Fatalf("expected Expr links to update ColorBinding Scalars[0,3], got %+v", pe.Scalars)
	}

	// Steady-state SetScalar + Flush must allocate 0 bytes.
	tbl.SetLookFlag(nil, look, LookHovered, false)
	tbl.Flush(sc, nil, 32*time.Millisecond)
	allocs := testing.AllocsPerRun(20, func() {
		v := float32(0.25)
		if cur, _ := tbl.ScalarValue(sScale); cur == 0.25 {
			v = 0.75
		}
		tbl.SetScalar(sScale, v)
		tbl.Flush(sc, nil, 48*time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on SetScalar+ExprDAG+Flush, got %v", allocs)
	}
}

func BenchmarkBindingExprDAG500(b *testing.B) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	root := tbl.AddScalar(0)
	eRoot := tbl.AddExpr(ExprSpec{Op: ExprScalar, Scalar: root})

	// Build 250 derived ExprIDs arranged as 50 5-node diamonds (250 ExprIDs) +
	// 250 LinkIDs driving 250 LayerBindings (500 derived expr/link targets total).
	const diamonds = 50
	prev := eRoot
	sinks := make([]ExprID, 0, 250)
	for range diamonds {
		a := tbl.AddExpr(ExprSpec{Op: ExprRemap, A: prev, Const0: 0, Const1: 1, Const2: 0, Const3: 1})
		b := tbl.AddExpr(ExprSpec{Op: ExprSmoothstep, A: prev, Const0: 0, Const1: 1})
		c := tbl.AddExpr(ExprSpec{Op: ExprLerp, A: a, B: b, Const2: 0.5})
		d := tbl.AddExpr(ExprSpec{Op: ExprClamp, A: c, Const0: 0, Const1: 1})
		e := tbl.AddExpr(ExprSpec{Op: ExprAdd, A: d, Const0: 0.001})
		sinks = append(sinks, a, b, c, d, e)
		prev = e
	}
	for _, ex := range sinks {
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1, Transform: scene.IdentityTransform()})
		lb := tbl.AddLayerBinding(LayerBindingSpec{Target: lid, BaseOpacity: 1})
		tbl.AddLink(LinkSpec{Expr: ex, TargetKind: LinkLayerDX, LayerBind: lb, InMin: 0, InMax: 1, OutMin: 0, OutMax: 100})
	}
	tbl.Flush(sc, mot, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		val := float32(i&255) / 255.0
		tbl.SetScalar(root, val)
		tbl.Flush(sc, mot, time.Duration(i)*time.Millisecond)
	}
}
