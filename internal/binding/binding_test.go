package binding

import (
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/internal/motion"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
)

func TestMixPremulOklabAndLinearPreservesMidpointLightness(t *testing.T) {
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
}

func TestTokensLooksBindingsAndLinksFlush(t *testing.T) {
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
		Target:        lid,
		BaseOpacity:   0,
		Look:          look,
		HoverLiftY:    -6,
		HoverOpacity:  0.5,
		HasClip:      true,
		ClipFlags:    scene.LayerClipRect,
		BaseClip:     platform.RectF{X: 0, Y: 0, W: 50, H: 50},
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
