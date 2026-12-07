package binding

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
	"github.com/ekesti/etch/sys/input"
	"image"
	"math"
	"testing"
	"time"
)

func TestMixPremulOklabAndLinearPreservesMidpointLightness(t *testing.T) {
	t.Parallel()
	red := PremulRGBA(1, 0, 0, 1)
	cyan := PremulRGBA(0, 1, 1, 1)

	midSRGB := MixPremul(MixSRGB, red, cyan, 0.5)
	midOklab := MixPremul(MixOklab, red, cyan, 0.5)
	if midSRGB == midOklab {
		t.Fatalf("expected Oklab midpoint to differ perceptually from sRGB midpoint: %v", midOklab)
	}
	for _, c := range midOklab {
		if math.IsNaN(float64(c)) || c < 0 || c > 1 {
			t.Fatalf("out-of-range Oklab channel %v in %v", c, midOklab)
		}
	}

	// Mixing opaque blue toward transparent (a=0) should preserve blue chroma without muddy black.
	blue := PremulRGBA(0, 0.4, 1, 1)
	trans := [4]float32{}
	midAlpha := MixPremul(MixOklab, blue, trans, 0.5)
	if math.Abs(float64(midAlpha[3]-0.5)) > 0.02 || midAlpha[2] <= midAlpha[0] {
		t.Fatalf("unexpected alpha-zero Oklab blend: %v", midAlpha)
	}

	// Fading any color from alpha 0.85 -> 0 or tiny non-zero alpha must preserve straight RGB without darkening.
	gray := PremulRGBA(23.0/255.0, 23.0/255.0, 22.0/255.0, 0.85)
	fadeOklab := MixPremul(MixOklab, gray, trans, 0.5)
	fadeLinear := MixPremul(MixLinear, gray, trans, 0.5)
	for _, res := range [][4]float32{fadeOklab, fadeLinear} {
		if math.Abs(float64(res[3]-0.425)) > 0.01 {
			t.Fatalf("expected alpha 0.425, got %v", res)
		}
		straightR := res[0] / res[3]
		if math.Abs(float64(straightR-23.0/255.0)) > 0.005 {
			t.Fatalf("fade-to-transparent darkened straight RGB: got %v, want %v (res=%v)", straightR, 23.0/255.0, res)
		}
	}
}

func TestTokensLooksBindingsAndLinksFlush(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tBase := tbl.AddColorToken(PremulRGBA(0.2, 0.25, 0.3, 1))
	tHover := tbl.AddColorToken(PremulRGBA(0.3, 0.55, 0.9, 1))
	tPress := tbl.AddColorToken(PremulRGBA(0.1, 0.3, 0.7, 1))

	look := tbl.AddLook(DefaultLookSpec)
	tbl.WatchLook(look, 7)
	tbl.WatchToken(tBase, 3)

	pid, _ := sc.Params().Alloc(scene.ParamEntry{})
	cid := tbl.AddColorBinding(ColorBindingSpec{
		Target: pid,
		Base:   tBase,
		Hover:  tHover,
		Press:  tPress,
		Look:   look,
		Mix:    MixOklab,
	})

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible | scene.LayerSnapOnSettle, Opacity: 1})
	spX := mot.AddSpring(motion.SpringSnappy, 0, 80, nil)
	lbID := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseX:       10,
		BaseY:       20,
		BaseOpacity: 1,
		TranslateX:  spX,
		Look:        look,
		PressScale:  0.95,
	})

	// Tier-2 link maps Look hover [0..1] -> ParamScalar0 [0..12] and LayerDY [0..-4].
	tbl.AddLink(LinkSpec{
		Look:       look,
		Channel:    ChannelHover,
		TargetKind: LinkParamScalar0,
		ColorBind:  cid,
		InMin:      0,
		InMax:      1,
		OutMin:     0,
		OutMax:     12,
		Clamp:      true,
	})
	tbl.AddLink(LinkSpec{
		Look:       look,
		Channel:    ChannelHover,
		TargetKind: LinkLayerDY,
		LayerBind:  lbID,
		InMin:      0,
		InMax:      1,
		OutMin:     0,
		OutMax:     -4,
		Clamp:      true,
	})

	// Trigger Hover + Press.
	tbl.SetLookFlag(mot, look, LookHovered, true)
	tbl.SetLookFlag(mot, look, LookPressed, true)

	scopes := tbl.Scopes.Drain(nil)
	if len(scopes) != 1 || scopes[0] != 7 {
		t.Fatalf("unexpected dirty scopes after look flip: %v", scopes)
	}

	now := time.Duration(0)
	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}

	pEntry := sc.Params().Entries()[pid]
	if math.Abs(float64(pEntry.Scalars[0]-12)) > 0.05 {
		t.Fatalf("expected LinkParamScalar0 to settle near 12, got %v", pEntry.Scalars[0])
	}
	if pEntry.Color != tbl.tokens[tPress].color {
		t.Fatalf("expected settled Hover+Press color %v, got %v", tbl.tokens[tPress].color, pEntry.Color)
	}

	layerDesc, ok := sc.Layers().Get(lid)
	if !ok {
		t.Fatal("expected alive layer")
	}
	// Expected settled transform: tx = BaseX(10) + spX(80) = 90; ty = BaseY(20) + LinkDY(-4) = 16; scale = 0.95
	if math.Abs(float64(layerDesc.Transform[4]-90)) > 0.1 ||
		math.Abs(float64(layerDesc.Transform[5]-16)) > 0.1 ||
		math.Abs(float64(layerDesc.Transform[0]-0.95)) > 0.01 {
		t.Fatalf("unexpected settled Layer transform: %v", layerDesc.Transform)
	}
	if layerDesc.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected LayerInMotion to clear once all tracks settled (SnapOnSettle)")
	}

	// Token mutation marks scope 3 and updates ParamEntry automatically.
	nextCol := PremulRGBA(0.9, 0.9, 0.9, 1)
	tbl.SetTokenColor(tBase, nextCol)
	scopes = tbl.Scopes.Drain(scopes[:0])
	if len(scopes) != 1 || scopes[0] != 3 {
		t.Fatalf("expected Scope 3 dirty after token change, got %v", scopes)
	}
}

func TestBindingAuditHardening(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tBase := tbl.AddColorToken(PremulRGBA(1, 0, 0, 1))
	tHover := tbl.AddColorToken(PremulRGBA(0, 1, 0, 1))
	look := tbl.AddLook(DefaultLookSpec)

	// 1. OpacityMotion settles cleanly down to exact 0 alpha, BaseOpacity==0 initializes cleanly,
	//    and settled Look causes 0 idle writes on subsequent Flush calls.
	pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: PremulRGBA(1, 1, 1, 1)})
	opFade := mot.AddSpring(motion.SpringSnappy, 1, 0, nil)
	cid := tbl.AddColorBinding(ColorBindingSpec{
		Target:        pid,
		Base:          tBase,
		Hover:         tHover,
		Look:          look,
		OpacityMotion: opFade,
	})

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible | scene.LayerSnapOnSettle, Opacity: 1})
	lbid := tbl.AddLayerBinding(LayerBindingSpec{
		Target:       lid,
		BaseOpacity:  0,
		Look:         look,
		HoverLiftY:   -6,
		HoverOpacity: 0.5,
		HasClip:      true,
		ClipFlags:    scene.LayerClipRect,
		BaseClip:     geom.RectF{X: 0, Y: 0, W: 50, H: 50},
	})
	_ = cid

	tbl.SetLookFlag(mot, look, LookHovered, true)
	now := time.Duration(0)
	tbl.Flush(sc, mot, now)

	// Initial BaseOpacity == 0 must flush immediately onto scene layer (not suppressed by 0 == 0).
	if d, ok := sc.Layers().Get(lid); !ok || d.Opacity != 0 {
		t.Fatalf("expected initial BaseOpacity 0 to flush, got %+v", d)
	}
	// LookHovered active must set LayerInMotion for HoverLiftY.
	if d, _ := sc.Layers().Get(lid); d.Flags&scene.LayerInMotion == 0 {
		t.Fatal("expected Look-driven LayerBinding to set LayerInMotion while active")
	}

	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}
	if p := sc.Params().Entries()[pid]; p.Color[3] != 0 {
		t.Fatalf("expected OpacityMotion to flush settled alpha=0, got %+v", p)
	}
	if d, _ := sc.Layers().Get(lid); d.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected Look-driven LayerInMotion to clear on settle")
	}

	// Next idle Flush must do zero Param/Brush/Layer writes (no Look self-dirtying loop).
	pc, bc, lc := tbl.Flush(sc, mot, now+8*time.Millisecond)
	if pc || bc || lc {
		t.Fatalf("expected 0 writes on idle settled Flush, got p=%v b=%v l=%v", pc, bc, lc)
	}

	// 2. LinkLayerClipW == 0 overrides positive BaseClip.W cleanly.
	clipSp := mot.AddSpring(motion.SpringSnappy, 100, 0, nil)
	lid2, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
	lb2 := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid2,
		BaseOpacity: 1,
		HasClip:     true,
		ClipFlags:   scene.LayerClipRect,
	})
	tbl.AddLink(LinkSpec{
		Motion:     clipSp,
		TargetKind: LinkLayerClipW,
		LayerBind:  lb2,
		InMin:      0,
		InMax:      100,
		OutMin:     0,
		OutMax:     100,
	})
	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}
	if d, _ := sc.Layers().Get(lid2); d.ClipBounds.W != 0 {
		t.Fatalf("expected LinkLayerClipW to settle at 0, got %v", d.ClipBounds.W)
	}

	// 3. FreeLayerBinding mid-motion clears LayerInMotion & FreeLook releases tracks.
	tbl.SetLookFlag(mot, look, LookHovered, false)
	tbl.FreeLayerBinding(lbid)
	tbl.Flush(sc, mot, now+8*time.Millisecond)
	if d, _ := sc.Layers().Get(lid); d.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected FreeLayerBinding mid-motion to clear LayerInMotion on next Flush")
	}
	tbl.FreeLook(mot, look)
	if mot.ActiveCount() != 0 {
		t.Fatalf("expected FreeLook to release its active tracks, active=%d", mot.ActiveCount())
	}
}

func BenchmarkBindingFlush100OklabAndLayers(b *testing.B) {
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tA := tbl.AddColorToken(PremulRGBA(0.2, 0.3, 0.4, 1))
	tB := tbl.AddColorToken(PremulRGBA(0.4, 0.7, 0.95, 1))
	var looks [100]LookID
	var spXs [100]motion.TrackID
	for i := range 100 {
		looks[i] = tbl.AddLook(DefaultLookSpec)
		pid, _ := sc.Params().Alloc(scene.ParamEntry{})
		tbl.AddColorBinding(ColorBindingSpec{Target: pid, Base: tA, Hover: tB, Look: looks[i], Mix: MixOklab})
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
		spXs[i] = mot.AddSpring(motion.SpringSnappy, 0, 100, nil)
		tbl.AddLayerBinding(LayerBindingSpec{Target: lid, BaseX: float32(i), BaseOpacity: 1, TranslateX: spXs[i], Look: looks[i]})
		tbl.SetLookFlag(mot, looks[i], LookHovered, true)
	}

	now := time.Duration(0)
	b.ReportAllocs()
	for b.Loop() {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			for i := range 100 {
				mot.SetSpringValue(spXs[i], 0)
				mot.SetSpringTarget(spXs[i], 100, nil, nil)
				tbl.SetLookFlag(mot, looks[i], LookHovered, false)
				tbl.SetLookFlag(mot, looks[i], LookHovered, true)
			}
		}
	}
}

func TestBindingSparse1000ZeroAllocAndExternalWake(t *testing.T) {
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tBase := tbl.AddColorToken(PremulRGBA(0.2, 0.2, 0.2, 1))
	tHover := tbl.AddColorToken(PremulRGBA(0.3, 0.5, 0.9, 1))

	const nBindings = 1000
	var sp0, spOp0, sc0 motion.TrackID
	var lid0 scene.LayerID
	var pid0 scene.ParamID
	var look0 LookID

	for i := range nBindings {
		look := tbl.AddLook(DefaultLookSpec)
		pid, _ := sc.Params().Alloc(scene.ParamEntry{})
		var opMot motion.TrackID
		if i == 0 {
			opMot = mot.AddSpring(motion.SpringSnappy, 1, 1, nil) // settled track
			spOp0 = opMot
			pid0 = pid
			look0 = look
		}
		tbl.AddColorBinding(ColorBindingSpec{
			Target:        pid,
			Base:          tBase,
			Hover:         tHover,
			Look:          look,
			OpacityMotion: opMot,
		})
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible | scene.LayerSnapOnSettle, Opacity: 1})
		var tx motion.TrackID
		var scTrack motion.TrackID
		if i == 0 {
			tx = mot.AddSpring(motion.SpringSnappy, 0, 0, nil) // settled track
			scTrack = mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 500, ViewportSize: 100}, 0)
			sp0 = tx
			sc0 = scTrack
			lid0 = lid
		}
		tbl.AddLayerBinding(LayerBindingSpec{
			Target:      lid,
			BaseX:       float32(i),
			BaseOpacity: 1,
			TranslateX:  tx,
			ScrollY:     scTrack,
			Look:        look,
			HoverLiftY:  -4,
		})
	}

	// Initial flush initializes all 1000 bindings.
	now := time.Duration(0)
	tbl.Flush(sc, mot, now)

	// Idle steady-state Flush must allocate 0 bytes.
	if allocs := testing.AllocsPerRun(20, func() {
		pc, bc, lc := tbl.Flush(sc, mot, now)
		if pc || bc || lc {
			t.Fatalf("unexpected change during idle Flush: p=%v b=%v l=%v", pc, bc, lc)
		}
	}); allocs != 0 {
		t.Fatalf("idle 1000-binding Flush allocs = %v, want 0", allocs)
	}

	// Wake a single settled track externally via motion.Manager without touching Table directly.
	mot.SetSpringTarget(sp0, 42, nil, nil)
	mot.ApplyScroll(sc0, 18, input.ScrollPhaseChanged, true, 0.008, nil)
	mot.SetSpringTarget(spOp0, 0.5, nil, nil)
	tbl.Flush(sc, mot, now)

	// Warm up one active frame, then assert 0 allocs/op on active sparse Flush.
	now += 8 * time.Millisecond
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)
	if allocs := testing.AllocsPerRun(20, func() {
		now += 8 * time.Millisecond
		mot.Step(now, false)
		tbl.Flush(sc, mot, now)
	}); allocs != 0 {
		t.Fatalf("sparse active 1000-binding Flush allocs = %v, want 0", allocs)
	}

	// External SetSpringValue snap on settled track must also propagate cleanly.
	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}
	mot.SetSpringValue(sp0, 77)
	tbl.Flush(sc, mot, now)
	if d, _ := sc.Layers().Get(lid0); math.Abs(float64(d.Transform[4]-77)) > 0.01 {
		t.Fatalf("expected snapped sp0=77 to update layer, got tx=%v", d.Transform[4])
	}
	mot.SetSpringValue(spOp0, 0.25)
	tbl.Flush(sc, mot, now)
	if p := sc.Params().Entries()[pid0]; math.Abs(float64(p.Color[3]-0.25)) > 0.01 {
		t.Fatalf("expected snapped opMot=0.25 to update param alpha, got %v", p.Color[3])
	}

	// Look flip propagates cleanly even with 1000 bindings.
	tbl.SetLookFlag(mot, look0, LookHovered, true)
	now += 8 * time.Millisecond
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)
	if d, _ := sc.Layers().Get(lid0); d.Flags&scene.LayerInMotion == 0 {
		t.Fatal("expected LookHovered to set LayerInMotion")
	}
}

func BenchmarkBindingFlush1000Idle(b *testing.B) {
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)
	tBase := tbl.AddColorToken(PremulRGBA(0.2, 0.3, 0.4, 1))
	tHover := tbl.AddColorToken(PremulRGBA(0.4, 0.7, 0.95, 1))
	for i := range 1000 {
		look := tbl.AddLook(DefaultLookSpec)
		pid, _ := sc.Params().Alloc(scene.ParamEntry{})
		tbl.AddColorBinding(ColorBindingSpec{Target: pid, Base: tBase, Hover: tHover, Look: look})
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
		tbl.AddLayerBinding(LayerBindingSpec{Target: lid, BaseX: float32(i), BaseOpacity: 1, Look: look})
	}
	now := time.Duration(0)
	tbl.Flush(sc, mot, now)
	b.ReportAllocs()
	for b.Loop() {
		now += 8 * time.Millisecond
		tbl.Flush(sc, mot, now)
	}
}

func BenchmarkBindingFlush1000Sparse1Active(b *testing.B) {
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)
	tBase := tbl.AddColorToken(PremulRGBA(0.2, 0.3, 0.4, 1))
	tHover := tbl.AddColorToken(PremulRGBA(0.4, 0.7, 0.95, 1))
	var activeSp motion.TrackID
	var activeLook LookID
	for i := range 1000 {
		look := tbl.AddLook(DefaultLookSpec)
		pid, _ := sc.Params().Alloc(scene.ParamEntry{})
		tbl.AddColorBinding(ColorBindingSpec{Target: pid, Base: tBase, Hover: tHover, Look: look})
		lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
		var sp motion.TrackID
		if i == 0 {
			sp = mot.AddSpring(motion.SpringSnappy, 0, 100, nil)
			activeSp = sp
			activeLook = look
			tbl.SetLookFlag(mot, look, LookHovered, true)
		}
		tbl.AddLayerBinding(LayerBindingSpec{Target: lid, BaseX: float32(i), BaseOpacity: 1, TranslateX: sp, Look: look})
	}
	now := time.Duration(0)
	tbl.Flush(sc, mot, now)
	b.ReportAllocs()
	for b.Loop() {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			mot.SetSpringValue(activeSp, 0)
			mot.SetSpringTarget(activeSp, 100, nil, nil)
			tbl.SetLookFlag(mot, activeLook, LookHovered, false)
			tbl.SetLookFlag(mot, activeLook, LookHovered, true)
		}
	}
}

func TestReduceMotionSettlePropagatesAndBindingLifecycleHardening(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	tBase := tbl.AddColorToken(PremulRGBA(1, 0, 0, 1))
	pid, _ := sc.Params().Alloc(scene.ParamEntry{})
	opTr := mot.AddTween(motion.TweenSpec{Duration: 120 * time.Millisecond}, 1, 1, nil)
	mot.Step(10*time.Millisecond, false)
	cb := tbl.AddColorBinding(ColorBindingSpec{Target: pid, Base: tBase, OpacityMotion: opTr})

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
	tx := mot.AddSpring(motion.SpringSnappy, 0, 0, nil)
	mot.Step(20*time.Millisecond, false)
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseOpacity: 1,
		TranslateX:  tx,
		HasClip:     true,
		ClipFlags:   scene.LayerClipRect,
		BaseClip:    geom.RectF{X: 0, Y: 0, W: 100, H: 100},
	})
	tbl.AddLink(LinkSpec{
		Motion:     tx,
		TargetKind: LinkLayerDX,
		LayerBind:  lb,
		InMin:      0,
		InMax:      100,
		OutMin:     0,
		OutMax:     10,
	})
	tbl.Flush(sc, mot, 20*time.Millisecond)

	// Retarget settled tracks, then Step with reducedMotion=true BEFORE Flush: final values must still flush!
	mot.SetSpringTarget(tx, 100, nil, nil)
	mot.RetargetTween(opTr, motion.TweenSpec{Duration: 120 * time.Millisecond}, 0.25, nil)
	mot.Step(40*time.Millisecond, true)
	pChg, _, lChg := tbl.Flush(sc, mot, 40*time.Millisecond)
	if !pChg || !lChg {
		t.Fatalf("expected reducedMotion single-step settle to flush bindings: pChg=%v lChg=%v", pChg, lChg)
	}
	entry, _ := sc.Params().Get(pid)
	if math.Abs(float64(entry.Color[3]-0.25)) > 1e-3 {
		t.Fatalf("expected settled Color alpha 0.25, got %v", entry.Color[3])
	}
	ld, _ := sc.Layers().Get(lid)
	if math.Abs(float64(ld.Transform[4]-110)) > 1e-3 {
		t.Fatalf("expected settled Layer Transform[4]=110 (100+10 link), got %v", ld.Transform[4])
	}

	// In-place SetLayerClip and SetBrushGeometry preserve Links and flush updates.
	if !tbl.SetLayerClip(lb, true, scene.LayerClipRounded, geom.RectF{X: 4, Y: 5, W: 80, H: 60}, [4]float32{6, 6, 6, 6}, 0) {
		t.Fatal("SetLayerClip failed")
	}
	bid, _ := sc.Brushes().Alloc(scene.BrushGPU{})
	bb := tbl.AddBrushBinding(BrushBindingSpec{Target: bid, Kind: scene.BrushLinearGradient, StartBase: tBase, EndBase: tBase})
	if !tbl.SetBrushGeometry(bb, [2]float32{1, 2}, [2]float32{30, 40}, [2]float32{0.1, 0.9}) {
		t.Fatal("SetBrushGeometry failed")
	}
	_, bChg, lClipChg := tbl.Flush(sc, mot, 50*time.Millisecond)
	if !bChg || !lClipChg {
		t.Fatalf("expected SetLayerClip/SetBrushGeometry flush changes: bChg=%v lChg=%v", bChg, lClipChg)
	}
	ld, _ = sc.Layers().Get(lid)
	if ld.ClipBounds.W != 80 || ld.Flags&scene.LayerClipRounded == 0 {
		t.Fatalf("unexpected updated layer clip: %+v", ld)
	}

	// Deduplicated WatchToken/WatchLook and UnwatchToken/UnwatchLook.
	tbl.WatchToken(tBase, 11)
	tbl.WatchToken(tBase, 11)
	if len(tbl.tokens[tBase].scopeDeps) != 1 {
		t.Fatalf("expected deduplicated WatchToken scopeDeps, got %v", tbl.tokens[tBase].scopeDeps)
	}
	tbl.UnwatchToken(tBase, 11)
	if len(tbl.tokens[tBase].scopeDeps) != 0 {
		t.Fatalf("expected empty scopeDeps after UnwatchToken, got %v", tbl.tokens[tBase].scopeDeps)
	}

	// Generational LookID rejects stale ID after FreeLook + AddLook reuses slot.
	look1 := tbl.AddLook(DefaultLookSpec)
	tbl.WatchLook(look1, 13)
	tbl.WatchLook(look1, 13)
	tbl.UnwatchLook(look1, 13)
	tbl.FreeLook(mot, look1)
	look2 := tbl.AddLook(DefaultLookSpec)
	if look1 == look2 {
		t.Fatalf("expected distinct generational LookID on slot reuse: %d", look1)
	}
	if tbl.SetLookFlag(mot, look1, LookHovered, true) {
		t.Fatal("stale LookID look1 unexpectedly mutated look2")
	}
	if tbl.LookFlagsOf(look2) != 0 {
		t.Fatal("look2 contaminated by stale LookID")
	}
	tbl.FreeColorBinding(cb)
}

func TestScalarIDChannelsDirectParamLinksAndZeroAlloc(t *testing.T) {
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	pCol, _ := sc.Params().Alloc(scene.ParamEntry{})
	pOpacity, _ := sc.Params().Alloc(scene.ParamEntry{Color: [4]float32{1, 1, 1, 1}})
	bID, _ := sc.Brushes().Alloc(scene.BrushGPU{})

	tA := tbl.AddColorToken([4]float32{0, 0, 0, 1})
	tB := tbl.AddColorToken([4]float32{1, 0.5, 0.25, 1})

	tr := mot.AddTween(motion.TweenSpec{Duration: 100 * time.Millisecond}, 0, 1, nil)
	mot.Step(0, false)
	scMix := tbl.AddScalarTrack(tr, 0)
	scChan := tbl.AddScalar(2.5)
	tbl.WatchScalar(scChan, 17)

	cb := tbl.AddColorBinding(ColorBindingSpec{
		Target:         pCol,
		Base:           tA,
		Mix:            MixLinear,
		MixScalar:      scMix,
		MixTarget:      tB,
		ScalarChannels: [4]ScalarID{scChan, 0, 0, 0},
	})
	bb := tbl.AddBrushBinding(BrushBindingSpec{
		Target:    bID,
		Kind:      scene.BrushLinearGradient,
		StartBase: tA,
		EndBase:   tA,
		Mix:       MixLinear,
		MixScalar: scMix,
		StartMix:  tB,
		EndMix:    tB,
	})
	lk := tbl.AddLink(LinkSpec{
		Scalar:      scMix,
		TargetKind:  LinkParamAlpha,
		TargetParam: pOpacity,
		InMin:       0,
		InMax:       1,
		OutMin:      0,
		OutMax:      1,
		Clamp:       true,
	})

	// Initial flush at t=0.
	paramChg, brushChg, _ := tbl.Flush(sc, mot, 0)
	if !paramChg || !brushChg {
		t.Fatalf("expected initial scalar/brush flush changes, got param=%v brush=%v", paramChg, brushChg)
	}
	if got, _ := sc.Params().Get(pCol); got.Scalars[0] != 2.5 {
		t.Fatalf("expected Scalars[0]=2.5 from scChan, got %+v", got)
	}

	// Mid-tween at 50ms updates color, brush, and direct TargetParam scalars.
	mot.Step(50*time.Millisecond, false)
	tbl.Flush(sc, mot, 50*time.Millisecond)
	if v, ok := tbl.ScalarValue(scMix); !ok || v <= 0.4 || v >= 0.6 {
		t.Fatalf("expected scMix around 0.5 at mid-tween, got %v ok=%v", v, ok)
	}
	if opEntry, _ := sc.Params().Get(pOpacity); opEntry.Color[3] != 1 || opEntry.Scalars[0] <= 0.4 {
		t.Fatalf("expected TargetParam to keep Color[3]=1 and update Scalars[0]~0.5, got %+v", opEntry)
	}

	// Explicit SetScalar notifies watched scopeID and updates bound param in 0 allocs/op.
	tbl.SetScalar(scChan, 9.0)
	drained := tbl.Scopes.Drain(nil)
	if len(drained) != 1 || drained[0] != 17 {
		t.Fatalf("expected scope 17 dirtied by SetScalar, got %v", drained)
	}
	tbl.Flush(sc, mot, 50*time.Millisecond)
	if got, _ := sc.Params().Get(pCol); got.Scalars[0] != 9.0 {
		t.Fatalf("expected Scalars[0]=9.0, got %+v", got)
	}

	// Generational ScalarID prevents stale reuse aliasing, and SetScalar + Flush is 0 allocs/op.
	scIter := 0
	allocs := testing.AllocsPerRun(50, func() {
		scIter++
		if scIter&1 == 0 {
			tbl.SetScalar(scChan, 3.0)
		} else {
			tbl.SetScalar(scChan, 4.0)
		}
		tbl.Flush(sc, mot, 50*time.Millisecond)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs/op on SetScalar+Flush, got %v", allocs)
	}
	tbl.FreeScalar(mot, scChan)
	scNew := tbl.AddScalar(1.0)
	if scNew == scChan || tbl.SetScalar(scChan, 99.0) {
		t.Fatalf("expected stale ScalarID %v rejected after free/reuse %v", scChan, scNew)
	}

	// FreeLink cleanly resets TargetParam back to 0 without affecting other targets.
	tbl.FreeLink(lk)
	tbl.Flush(sc, mot, 60*time.Millisecond)
	if opEntry, _ := sc.Params().Get(pOpacity); opEntry.Scalars[0] != 0 {
		t.Fatalf("expected TargetParam Scalars[0] reset to 0 after FreeLink, got %+v", opEntry)
	}
	_ = cb
	_ = bb
}

func TestBindingInPlaceUpdatesLiteralColorsScaleXYAndClipDiff(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	pCol, _ := sc.Params().Alloc(scene.ParamEntry{})
	twMix := mot.AddTween(motion.TweenSpec{Duration: 100 * time.Millisecond}, 0, 1, nil)
	mot.Step(0, false)
	cb := tbl.AddColorBinding(ColorBindingSpec{
		Target:      pCol,
		BaseColor:   [4]float32{1, 0, 0, 1},
		Mix:         MixLinear,
		MixColor:    [4]float32{0, 0, 1, 1},
		HasMixColor: true,
		MixMotion:   twMix,
	})
	tbl.Flush(sc, mot, 0)
	if e, _ := sc.Params().Get(pCol); math.Abs(float64(e.Color[0]-1)) > 1e-4 {
		t.Fatalf("t=0 literal ColorBindingSpec mismatch: %+v", e)
	}
	mot.Step(50*time.Millisecond, false)
	tbl.Flush(sc, mot, 50*time.Millisecond)
	if e, _ := sc.Params().Get(pCol); e.Color[0] >= 0.9 || e.Color[2] <= 0.1 {
		t.Fatalf("mid MixMotion ColorBindingSpec mismatch: %+v", e)
	}

	// SetColorBinding preserves id/gen + active Link.
	scAlpha := tbl.AddScalar(0.5)
	lkAlpha := tbl.AddLink(LinkSpec{Scalar: scAlpha, TargetKind: LinkParamAlpha, ColorBind: cb, InMax: 1, OutMax: 1})
	tbl.SetColorBinding(cb, ColorBindingSpec{
		Target:    pCol,
		BaseColor: [4]float32{0, 1, 0, 1},
	})
	tbl.Flush(sc, mot, 60*time.Millisecond)
	if e, _ := sc.Params().Get(pCol); math.Abs(float64(e.Color[1]-0.5)) > 1e-3 {
		t.Fatalf("SetColorBinding should keep live Link alpha=0.5 on new BaseColor, got %+v", e)
	}

	// LayerBinding: ExplicitBaseScale (0,0), LinkLayerScaleX/Y, SetLayerBinding, and clip radii/flags diffing.
	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:            lid,
		ExplicitBaseScale: true,
		BaseScaleX:        0,
		BaseScaleY:        0,
		BaseOpacity:       1,
		HasClip:           true,
		ClipFlags:         scene.LayerClipRect,
		BaseClip:          geom.RectF{W: 50, H: 40},
	})
	tbl.Flush(sc, mot, 60*time.Millisecond)
	ld, _ := sc.Layers().Get(lid)
	if ld.Transform[0] != 0 || ld.Transform[3] != 0 {
		t.Fatalf("ExplicitBaseScale (0,0) coerced to (%v,%v)", ld.Transform[0], ld.Transform[3])
	}

	scSX := tbl.AddScalar(2)
	scSY := tbl.AddScalar(3)
	tbl.SetLayerBinding(lb, LayerBindingSpec{
		Target:            lid,
		ExplicitBaseScale: true,
		BaseScaleX:        1,
		BaseScaleY:        1,
		BaseOpacity:       1,
		HasClip:           true,
		ClipFlags:         scene.LayerClipRounded | scene.LayerClipSquircle,
		BaseClip:          geom.RectF{W: 50, H: 40},
		BaseClipRadii:     [4]float32{8, 8, 8, 8},
	})
	lkSX := tbl.AddLink(LinkSpec{Scalar: scSX, TargetKind: LinkLayerScaleX, LayerBind: lb, InMax: 1, OutMax: 1})
	lkSY := tbl.AddLink(LinkSpec{Scalar: scSY, TargetKind: LinkLayerScaleY, LayerBind: lb, InMax: 1, OutMax: 1})
	tbl.Flush(sc, mot, 70*time.Millisecond)
	ld, _ = sc.Layers().Get(lid)
	if ld.Transform[0] != 2 || ld.Transform[3] != 3 {
		t.Fatalf("LinkLayerScaleX/Y expected (2,3), got (%v,%v)", ld.Transform[0], ld.Transform[3])
	}
	if ld.Flags&scene.LayerClipSquircle == 0 || ld.ClipRadii[0] != 8 {
		t.Fatalf("clip flags/radii diff failed to flush: flags=%v radii=%v", ld.Flags, ld.ClipRadii)
	}

	// SetLink retargets scSY -> LinkLayerDX in place.
	if !tbl.SetLink(lkSY, LinkSpec{Scalar: scSY, TargetKind: LinkLayerDX, LayerBind: lb, InMax: 1, OutMax: 1}) {
		t.Fatal("SetLink failed")
	}
	tbl.Flush(sc, mot, 80*time.Millisecond)
	ld, _ = sc.Layers().Get(lid)
	if ld.Transform[3] != 1 || ld.Transform[4] != 3 {
		t.Fatalf("SetLink retarget expected sy=1 dx=3, got sy=%v dx=%v", ld.Transform[3], ld.Transform[4])
	}
	tbl.FreeLink(lkAlpha)
	tbl.FreeLink(lkSX)
	tbl.FreeLink(lkSY)
}

func TestLayerBindingTransformOriginPivot(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	lid, ok := sc.Layers().Alloc(scene.LayerDesc{Opacity: 1, Transform: scene.IdentityTransform()})
	if !ok {
		t.Fatal("Alloc layer failed")
	}
	scScale := tbl.AddScalar(0.5)
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseX:       100,
		BaseY:       80,
		BaseOpacity: 1,
		OriginX:     50, // center of 100x40 box
		OriginY:     20,
	})
	lk := tbl.AddLink(LinkSpec{Scalar: scScale, TargetKind: LinkLayerScale, LayerBind: lb, InMax: 1, OutMax: 1})

	tbl.Flush(sc, mot, 0)
	ld, _ := sc.Layers().Get(lid)
	// Expected centered scale 0.5 around (50, 20): tx = 100 + 50 - 0.5*50 = 125, ty = 80 + 20 - 0.5*20 = 90.
	if ld.Transform[0] != 0.5 || ld.Transform[3] != 0.5 || ld.Transform[4] != 125 || ld.Transform[5] != 90 {
		t.Fatalf("TransformOrigin (50,20) scale=0.5 got Transform=%v, want [0.5 0 0 0.5 125 90]", ld.Transform)
	}

	// Update pivot in place to (0, 0) -> top-left origin.
	tbl.SetLayerOrigin(lb, 0, 0)
	tbl.Flush(sc, mot, 16*time.Millisecond)
	ld, _ = sc.Layers().Get(lid)
	if ld.Transform[4] != 100 || ld.Transform[5] != 80 {
		t.Fatalf("SetLayerOrigin(0,0) expected (100,80), got (%v,%v)", ld.Transform[4], ld.Transform[5])
	}
	tbl.FreeLink(lk)
	tbl.FreeLayerBinding(lb)
}

func TestLinkInvalidLookChannelNoPanic(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	pid, _ := sc.Params().Alloc(scene.ParamEntry{})
	look := tbl.AddLook(DefaultLookSpec)
	tbl.AddLink(LinkSpec{
		Look:        look,
		Channel:     LookChannel(99),
		TargetKind:  LinkParamScalar0,
		TargetParam: pid,
		InMin:       0,
		InMax:       1,
		OutMin:      5,
		OutMax:      10,
	})
	tbl.SetLookFlag(mot, look, LookHovered, true)
	tbl.Flush(sc, mot, 0)
	if e, _ := sc.Params().Get(pid); e.Scalars[0] != 5 {
		t.Fatalf("expected invalid LookChannel to evaluate source as 0 (OutMin=5), got %v", e.Scalars[0])
	}
}

func TestLookStateColorsPrecedenceOpacityAndRest(t *testing.T) {
	t.Parallel()
	sc := scene.NewScene(nil)
	mot := motion.NewManager()
	tbl := NewTable()

	spec := LookSpec{
		HoverIn:  motion.SpringSnappy,
		HoverOut: motion.SpringSnappy,
		PressIn:  motion.SpringSnappy,
		PressOut: motion.SpringSnappy,
		FocusIn:  motion.SpringSnappy,
		FocusOut: motion.SpringSnappy,
		Disable:  motion.SpringGentle,
	}
	look := tbl.AddLook(spec)
	if !tbl.LookIsAtRest(mot, look) {
		t.Fatal("fresh Look should be at rest")
	}

	// Custom spring spec update.
	tbl.SetLookSpec(look, LookSpec{
		HoverIn:  motion.SpringBouncy,
		HoverOut: motion.SpringGentle,
		PressIn:  motion.SpringSnappy,
		PressOut: motion.SpringSnappy,
		FocusIn:  motion.SpringSnappy,
		FocusOut: motion.SpringSnappy,
		Disable:  motion.SpringGentle,
	})

	baseCol := PremulRGBA(0.1, 0.1, 0.1, 1)
	hoverCol := PremulRGBA(0.2, 0.8, 0.2, 1)
	focusCol := PremulRGBA(0.2, 0.4, 0.9, 1)
	pressCol := PremulRGBA(0.9, 0.2, 0.2, 1)
	disCol := PremulRGBA(0.5, 0.5, 0.5, 1)

	pid, _ := sc.Params().Alloc(scene.ParamEntry{Color: baseCol})
	tbl.AddColorBinding(ColorBindingSpec{
		Target:    pid,
		BaseColor: baseCol,
		StateColors: [4][4]float32{
			ChannelHover:    hoverCol,
			ChannelPress:    pressCol,
			ChannelFocus:    focusCol,
			ChannelDisabled: disCol,
		},
		StateColorMask: (1 << ChannelHover) | (1 << ChannelPress) | (1 << ChannelFocus) | (1 << ChannelDisabled),
		Look:           look,
		Mix:            MixLinear,
	})

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{Flags: scene.LayerVisible, Opacity: 1})
	tbl.AddLayerBinding(LayerBindingSpec{
		Target:      lid,
		BaseOpacity: 1,
		Look:        look,
		StateOpacity: [4]float32{
			ChannelHover:    0.8,
			ChannelFocus:    0.6,
			ChannelPress:    0.4,
			ChannelDisabled: 0.2,
		},
		StateOpacityMask: (1 << ChannelHover) | (1 << ChannelPress) | (1 << ChannelFocus) | (1 << ChannelDisabled),
	})

	// Activate all 4 flags sequentially: Hover -> Focus -> Press -> Disabled.
	// Final precedence order must make Disabled win, then Press > Focus > Hover.
	tbl.SetLookFlag(nil, look, LookHovered|LookFocused|LookPressed, true)
	if tbl.LookIsAtRest(mot, look) {
		t.Fatal("Look with active flags must not report at rest")
	}
	tbl.Flush(sc, nil, 0)
	if p, _ := sc.Params().Get(pid); p.Color != pressCol {
		t.Fatalf("Hover+Focus+Press color = %v, want Press %v", p.Color, pressCol)
	}
	if d, _ := sc.Layers().Get(lid); math.Abs(float64(d.Opacity-0.4)) > 1e-4 {
		t.Fatalf("Hover+Focus+Press opacity = %v, want 0.4", d.Opacity)
	}

	// Dropping Press leaves Focus winning over Hover.
	tbl.SetLookFlag(nil, look, LookPressed, false)
	tbl.Flush(sc, nil, 0)
	if p, _ := sc.Params().Get(pid); p.Color != focusCol {
		t.Fatalf("Hover+Focus color = %v, want Focus %v", p.Color, focusCol)
	}
	if d, _ := sc.Layers().Get(lid); math.Abs(float64(d.Opacity-0.6)) > 1e-4 {
		t.Fatalf("Hover+Focus opacity = %v, want 0.6", d.Opacity)
	}

	// Disabled overrides everything.
	tbl.SetLookFlag(nil, look, LookDisabled, true)
	tbl.Flush(sc, nil, 0)
	if p, _ := sc.Params().Get(pid); p.Color != disCol {
		t.Fatalf("Disabled color = %v, want Disabled %v", p.Color, disCol)
	}
	if d, _ := sc.Layers().Get(lid); math.Abs(float64(d.Opacity-0.2)) > 1e-4 {
		t.Fatalf("Disabled opacity = %v, want 0.2", d.Opacity)
	}

	// Clear all flags and verify animated settle returns to rest cleanly.
	tbl.SetLookFlag(nil, look, LookHovered|LookFocused|LookDisabled, false)
	tbl.SetLookFlag(mot, look, LookHovered, true)
	if tbl.LookWeight(look, ChannelHover) != 0 {
		t.Fatalf("initial spring weight = %v, want 0", tbl.LookWeight(look, ChannelHover))
	}
	tbl.SetLookFlag(mot, look, LookHovered, false)
	now := time.Duration(0)
	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 && tbl.LookIsAtRest(mot, look) {
			break
		}
	}
	if !tbl.LookIsAtRest(mot, look) {
		t.Fatal("expected Look to return to rest after clearing Hover")
	}
}

func TestLinkLayerClipRadius(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	lid, _ := sc.Layers().Alloc(scene.LayerDesc{
		Flags:   scene.LayerVisible | scene.LayerClipRect,
		Opacity: 1,
	})
	radSp := mot.AddSpring(motion.SpringSnappy, 4, 24, nil)
	lb := tbl.AddLayerBinding(LayerBindingSpec{
		Target:    lid,
		HasClip:   true,
		ClipFlags: scene.LayerClipRect,
		BaseClip:  geom.RectF{X: 0, Y: 0, W: 100, H: 40},
	})
	tbl.AddLink(LinkSpec{
		Motion:     radSp,
		TargetKind: LinkLayerClipRadius,
		LayerBind:  lb,
		InMax:      1,
		OutMax:     1,
	})

	tbl.Flush(sc, mot, 0)
	d0, ok := sc.Layers().Get(lid)
	if !ok {
		t.Fatal("layer missing")
	}
	if d0.ClipRadii != ([4]float32{4, 4, 4, 4}) || d0.Flags&scene.LayerClipRounded == 0 {
		t.Fatalf("initial ClipRadii=%v Flags=%v, want [4 4 4 4] with LayerClipRounded", d0.ClipRadii, d0.Flags)
	}

	now := time.Duration(0)
	for range 120 {
		now += 8 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}
	d1, _ := sc.Layers().Get(lid)
	if math.Abs(float64(d1.ClipRadii[0]-24)) > 0.1 || d1.ClipRadii[0] != d1.ClipRadii[3] {
		t.Fatalf("settled ClipRadii=%v, want ~[24 24 24 24]", d1.ClipRadii)
	}
}

func TestScrollAndOpacityKeepTextSnappedWhileGeometrySetsInMotion(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	scrollLayer, ok := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle | scene.LayerExplicitTransform,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	if !ok {
		t.Fatal("Alloc scrollLayer failed")
	}
	scTrack := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200}, 0)
	opTrack := mot.AddTween(motion.TweenSpec{Duration: 80 * time.Millisecond}, 0.5, 1, nil)
	tbl.AddLayerBinding(LayerBindingSpec{
		Target:            scrollLayer,
		BaseScaleX:        1,
		BaseScaleY:        1,
		ExplicitBaseScale: true,
		BaseOpacity:       1,
		ScrollY:           scTrack,
		Opacity:           opTrack,
	})

	animLayer, ok := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	if !ok {
		t.Fatal("Alloc animLayer failed")
	}
	txTrack := mot.AddSpring(motion.SpringSnappy, 0, 50, nil)
	tbl.AddLayerBinding(LayerBindingSpec{
		Target:      animLayer,
		BaseOpacity: 1,
		TranslateX:  txTrack,
	})

	now := time.Duration(0)
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)

	// Start smooth discrete-wheel scroll at a fractional scale (1.5x) so subpixel scroll offsets occur.
	mot.ApplyScroll(scTrack, 120.3, input.ScrollPhaseNone, false, 0.008, nil)

	const scale = float32(1.5)
	vp := image.Rect(0, 0, 600, 400)
	prevY := float32(0)
	movedFrames := 0
	frame := 1

	for range 12 {
		now += 16 * time.Millisecond
		mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		frame++

		sd, _ := sc.Layers().Get(scrollLayer)
		if sd.Flags&scene.LayerInMotion != 0 {
			t.Fatalf("scroll/opacity layer set LayerInMotion during scroll at t=%v", now)
		}
		if sd.Transform[5] != prevY {
			movedFrames++
			prevY = sd.Transform[5]
		}

		plan := sc.Compile(vp, scale, frame)
		gpuLayer := plan.Layers[scrollLayer]
		if !gpuLayer.SnapText() {
			t.Fatalf("expected SnapText=true during active scroll at t=%v", now)
		}
		pxY := float64(gpuLayer.Transform[5]) * float64(scale)
		if math.Abs(pxY-math.Round(pxY)) > 1e-4 {
			t.Fatalf("expected scroll layer Y snapped to integer device pixels at scale %.1f, got %.6f px", scale, pxY)
		}

		if mot.IsActive(txTrack) {
			ad, _ := sc.Layers().Get(animLayer)
			if ad.Flags&scene.LayerInMotion == 0 {
				t.Fatalf("expected TranslateX spring to keep LayerInMotion=true at t=%v", now)
			}
		}
	}
	if movedFrames < 3 {
		t.Fatalf("expected active scroll binding to keep flushing across frames, movedFrames=%d", movedFrames)
	}

	// Settle all tracks and verify motionLayers eviction leaves idle Flush quiet.
	for range 240 {
		now += 16 * time.Millisecond
		act, _ := mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		if act == 0 {
			break
		}
	}
	if ad, _ := sc.Layers().Get(animLayer); ad.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected TranslateX layer LayerInMotion=false after settle")
	}
	if pc, bc, lc := tbl.Flush(sc, mot, now+16*time.Millisecond); pc || bc || lc {
		t.Fatalf("expected settled Flush to be a no-op, got p=%v b=%v l=%v", pc, bc, lc)
	}
}

func TestKeepSnappedStickyAndPerLinkSubpixelMotion(t *testing.T) {
	t.Parallel()
	tbl := NewTable()
	mot := motion.NewManager()
	sc := scene.NewScene(nil)

	// 1. Scroll parent + sticky child with KeepSnapped: true.
	scrollLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle | scene.LayerExplicitTransform,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	stickyLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Parent:    scrollLayer,
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle | scene.LayerIgnoreParentSnap,
		Opacity:   1,
		Transform: scene.TranslateTransform(0, 40),
	})

	scTrack := mot.AddScroll(motion.ScrollSpec{MinOffset: 0, MaxOffset: 1000, ViewportSize: 200}, 0)
	tbl.AddLayerBinding(LayerBindingSpec{
		Target:            scrollLayer,
		BaseScaleX:        1,
		BaseScaleY:        1,
		ExplicitBaseScale: true,
		BaseOpacity:       1,
		ScrollY:           scTrack,
	})
	stickyBind := tbl.AddLayerBinding(LayerBindingSpec{
		Target:            stickyLayer,
		BaseY:             40,
		BaseScaleX:        1,
		BaseScaleY:        1,
		ExplicitBaseScale: true,
		BaseOpacity:       1,
	})
	tbl.AddLink(LinkSpec{
		Motion:      scTrack,
		TargetKind:  LinkLayerDY,
		LayerBind:   stickyBind,
		InMin:       40,
		InMax:       840,
		OutMin:      0,
		OutMax:      800,
		Clamp:       true,
		KeepSnapped: true,
	})

	// 2. Mixed Look & mixed Links on a separate layer.
	mixLayer, _ := sc.Layers().Alloc(scene.LayerDesc{
		Flags:     scene.LayerVisible | scene.LayerSnapOnSettle,
		Opacity:   1,
		Transform: scene.IdentityTransform(),
	})
	mixLook := tbl.AddLook(DefaultLookSpec)
	mixBind := tbl.AddLayerBinding(LayerBindingSpec{
		Target:       mixLayer,
		BaseOpacity:  1,
		HoverOpacity: 0.6,
		PressScale:   0.95,
		Look:         mixLook,
	})
	settledX := mot.AddSpring(motion.SpringSnappy, 10, 10, nil)
	opTween := mot.AddTween(motion.TweenSpec{Duration: 80 * time.Millisecond}, 0.5, 1, nil)
	tbl.AddLink(LinkSpec{Motion: settledX, TargetKind: LinkLayerDX, LayerBind: mixBind, InMin: 0, InMax: 100, OutMin: 0, OutMax: 100})
	tbl.AddLink(LinkSpec{Motion: opTween, TargetKind: LinkLayerOpacity, LayerBind: mixBind, InMin: 0, InMax: 1, OutMin: 0, OutMax: 1})

	now := time.Duration(0)
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)

	// Start hover (opacity-only Look) + active opacity Link alongside settled DX Link.
	tbl.SetLookFlag(mot, mixLook, LookHovered, true)
	now += 16 * time.Millisecond
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)

	if md, _ := sc.Layers().Get(mixLayer); md.Flags&scene.LayerInMotion != 0 {
		t.Fatal("expected inactive PressScale/LinkLayerDX + active opacity Look/Link to keep LayerInMotion=false")
	}

	// Start active scroll past stickStart (40) via momentum at 1.5x scale.
	mot.ApplyScroll(scTrack, 80, input.ScrollPhaseChanged, false, 0.008, nil)
	mot.ApplyScroll(scTrack, 0, input.ScrollPhaseEnded, false, 0.008, nil)
	const scale = float32(1.5)
	vp := image.Rect(0, 0, 600, 400)
	frame := 1

	for range 8 {
		now += 16 * time.Millisecond
		mot.Step(now, false)
		tbl.Flush(sc, mot, now)
		frame++

		sd, _ := sc.Layers().Get(stickyLayer)
		if sd.Flags&scene.LayerInMotion != 0 {
			t.Fatalf("expected KeepSnapped sticky child to keep LayerInMotion=false during scroll at t=%v", now)
		}
		plan := sc.Compile(vp, scale, frame)
		gpuSticky := plan.Layers[stickyLayer]
		if !gpuSticky.SnapText() {
			t.Fatalf("expected sticky child SnapText=true during scroll at t=%v", now)
		}
		if math.Abs(float64(gpuSticky.Transform[5])) > 1e-4 {
			t.Fatalf("expected pinned sticky child screen Y == 0 during scroll at t=%v, got %.6f", now, gpuSticky.Transform[5])
		}
	}

	// Exact odd-integer scroll offset 95 at 1.5x scale (-95*1.5 = -142.5) produces
	// a -0.5px snap residual on scrollLayer; stickyLayer must still hold 0.0px jitter.
	mot.ApplyScroll(scTrack, 95-80, input.ScrollPhaseChanged, true, 0.016, nil)
	now += 16 * time.Millisecond
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)
	planOdd := sc.Compile(vp, scale, frame+1)
	if !planOdd.Layers[stickyLayer].SnapText() || math.Abs(float64(planOdd.Layers[stickyLayer].Transform[5])) > 1e-4 {
		t.Fatalf("odd half-px parent residual jittered stickyLayer: %+v", planOdd.Layers[stickyLayer])
	}

	// Pressing mixLook activates PressScale (geometry channel) -> must set LayerInMotion=true.
	tbl.SetLookFlag(mot, mixLook, LookPressed, true)
	now += 16 * time.Millisecond
	mot.Step(now, false)
	tbl.Flush(sc, mot, now)
	if md, _ := sc.Layers().Get(mixLayer); md.Flags&scene.LayerInMotion == 0 {
		t.Fatal("expected active PressScale LookPressed to set LayerInMotion=true")
	}
}
