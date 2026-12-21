package rt

import (
	"math"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/motion"
)

func almostEq32(a, b, eps float32) bool {
	return float32(math.Abs(float64(a-b))) <= eps
}

func TestChannelBankIsActivePropagatesChanExprAndCycleGuard(t *testing.T) {
	bank := NewChannelBank()
	base := bank.Create(ChanSpring, 0)
	// Chained expressions: e1 = base + 10, e2 = e1 * 2, e3 = lerp(0, 100, e2).
	e1 := bank.Create(ChanExpr, 0)
	bank.SetExpr(e1, ExprAdd, base, 0, 0, 0, 10)
	e2 := bank.Create(ChanExpr, 0)
	bank.SetExpr(e2, ExprMul, e1, 0, 0, 0, 2)
	e3 := bank.Create(ChanExpr, 0)
	bank.SetExpr(e3, ExprLerp, 0, 0, e2, 0, 100)

	// Idle initially.
	if bank.IsActive(base) || bank.IsActive(e1) || bank.IsActive(e2) || bank.IsActive(e3) {
		t.Fatalf("expected all channels idle initially")
	}

	// Animate base: derived exprs MUST immediately report IsActive == true even before StepAll.
	bank.Animate(base, 1, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 300, Damping: 30, Mass: 1}})
	if !bank.IsActive(base) || !bank.IsActive(e1) || !bank.IsActive(e2) || !bank.IsActive(e3) {
		t.Fatalf("expected IsActive to propagate immediately across chained ChanExprs before StepAll: base=%v e1=%v e2=%v e3=%v",
			bank.IsActive(base), bank.IsActive(e1), bank.IsActive(e2), bank.IsActive(e3))
	}

	// Arm settle notification on the deepest derived expression.
	bank.SetNotifySettle(e3, true)
	if settled := bank.TakeSettledChannels(nil); len(settled) != 0 {
		t.Fatalf("expected no premature settle while upstream is active, got %v", settled)
	}

	// Step until settled.
	for range 400 {
		if !bank.StepAll(16*time.Millisecond, false) {
			break
		}
	}
	if bank.IsActive(base) || bank.IsActive(e1) || bank.IsActive(e2) || bank.IsActive(e3) {
		t.Fatalf("expected all channels idle after settle: base=%v e1=%v e2=%v e3=%v",
			bank.IsActive(base), bank.IsActive(e1), bank.IsActive(e2), bank.IsActive(e3))
	}
	if settled := bank.TakeSettledChannels(nil); len(settled) != 1 || settled[0] != e3 {
		t.Fatalf("expected settle notification for e3=%v, got %v", e3, settled)
	}

	// Snap via Set while animating: derived exprs must report inactive immediately before StepAll.
	bank.Animate(base, 0, AnimSpec{Kind: ChanSpring, Spring: motion.SpringSpec{Stiffness: 300, Damping: 30, Mass: 1}})
	if !bank.IsActive(e3) {
		t.Fatalf("expected e3 active after retarget")
	}
	bank.Set(base, 0)
	if bank.IsActive(base) || bank.IsActive(e3) {
		t.Fatalf("expected base and e3 immediately inactive after Set: base=%v e3=%v", bank.IsActive(base), bank.IsActive(e3))
	}

	// Cycle guard: self-cycle and mutual 3-branch cycle must terminate cleanly and return false.
	cycA := bank.Create(ChanExpr, 0)
	cycB := bank.Create(ChanExpr, 0)
	bank.SetExpr(cycA, ExprLerp, cycB, cycB, cycB, 0, 1)
	bank.SetExpr(cycB, ExprLerp, cycA, cycA, cycA, 0, 1)
	if bank.IsActive(cycA) || bank.IsActive(cycB) {
		t.Fatalf("expected cyclic ChanExpr with no active root to report false")
	}
}

func TestTargetBorderColorFromToOklabAndInteractiveComposition(t *testing.T) {
	surf := NewSurface(nil, 400, 300, 1)
	chMix := surf.CreateChannel(ChanConst, 0.5)
	chOp := surf.CreateChannel(ChanConst, 0.5)

	fromCol := [4]float32{1, 0, 0, 1}
	toCol := [4]float32{0, 0, 1, 1}
	hoverCol := [4]float32{0, 1, 0, 1}

	var hOklab, hSRGB, hOp ItemHandle
	testCommitSurface(surf, 1, 1, 400, 300, 1, [4]float32{}, true, func(enc *Encoder) {
		// Item 0: Border Mix in Oklab + interactive hover border.
		hOklab = enc.FillRectBorderFlags(geom.RectF{X: 10, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{}, 2, fromCol, 0, scene.KindRect, 0, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetBorderColor, Channel: chMix, ItemSlot: hOklab.Slot,
			FromColor: fromCol, ToColor: toCol, MixOklab: true,
			Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		})
		enc.BindChannel(ChannelBind{
			TargetKind: TargetBorderColor, EventMask: EventHover, ItemSlot: hOklab.Slot,
			NodeID: 77, NodeGen: 1, FromColor: fromCol, ToColor: hoverCol,
			Bounds: geom.RectF{X: 10, Y: 10, W: 80, H: 40},
		})
		// Item 1: Border Mix in premul RGBA (MixOklab: false).
		hSRGB = enc.FillRectBorderFlags(geom.RectF{X: 100, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{}, 2, fromCol, 0, scene.KindRect, 0, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetBorderColor, Channel: chMix, ItemSlot: hSRGB.Slot,
			FromColor: fromCol, ToColor: toCol, MixOklab: false,
			Bounds: geom.RectF{X: 100, Y: 10, W: 80, H: 40},
		})
		// Item 2: BorderOpacity (0 -> toCol).
		hOp = enc.FillRectBorderFlags(geom.RectF{X: 200, Y: 10, W: 80, H: 40}, [4]float32{}, [4]float32{}, 2, [4]float32{}, 0, scene.KindRect, 0, scene.BucketUnified)
		enc.BindChannel(ChannelBind{
			TargetKind: TargetBorderColor, Channel: chOp, ItemSlot: hOp.Slot,
			ToColor: toCol, Bounds: geom.RectF{X: 200, Y: 10, W: 80, H: 40},
		})
	})
	_, _ = surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	work := surf.WorkScene()
	wantOklab := scene.OklabPremulLerp(fromCol, toCol, 0.5)
	gotOklab := work.Items[hOklab.Slot]
	if !almostEq32(gotOklab.Param[1], wantOklab[0], 1e-4) || !almostEq32(gotOklab.Param[2], wantOklab[1], 1e-4) || !almostEq32(gotOklab.Param[3], wantOklab[2], 1e-4) {
		t.Fatalf("Oklab TargetBorderColor = %v, want %v", gotOklab.Param[1:4], wantOklab[:3])
	}
	gotSRGB := work.Items[hSRGB.Slot]
	if !almostEq32(gotSRGB.Param[1], 0.5, 1e-4) || !almostEq32(gotSRGB.Param[2], 0, 1e-4) || !almostEq32(gotSRGB.Param[3], 0.5, 1e-4) {
		t.Fatalf("sRGB TargetBorderColor = %v, want [0.5 0 0.5]", gotSRGB.Param[1:4])
	}
	gotOp := work.Items[hOp.Slot]
	_, _, auxOp := scene.UnpackItemKind(gotOp.Kind)
	if !almostEq32(gotOp.Param[3], 0.5, 1e-4) || !almostEq32(unpackBorderAlpha(auxOp), 0.5, 0.01) {
		t.Fatalf("BorderOpacity TargetBorderColor Param=%v auxAlpha=%v, want b=0.5 a=0.5", gotOp.Param, unpackBorderAlpha(auxOp))
	}

	// Move chMix to 1.0 (pure blue), then trigger instant hover (green) and instant unhover:
	// Unhover must restore the LIVE mixed color (blue), NOT the stale build-time fromCol (red).
	surf.SetChannel(chMix, 1.0)
	_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)
	surf.ChannelBank().SetInteractiveStateMeta(surf.ActiveMeta(), InteractiveState{HoveredChain: []uint64{77}, HoveredGen: 1})
	_, _ = surf.StepFrame(16*time.Millisecond, 48*time.Millisecond)
	if p := surf.WorkScene().Items[hOklab.Slot].Param; !almostEq32(p[2], 1, 1e-4) {
		t.Fatalf("expected hovered border green, got %v", p)
	}
	// Idle hovered frame must not churn mutations.
	mIdle, _ := surf.ChannelBank().applyMetaToScene(surf.ActiveMeta(), surf.WorkScene(), nil, true)
	if mIdle != 0 {
		t.Fatalf("expected 0 mutations on settled hover frame, got %d", mIdle)
	}
	// Unhover -> must restore live chMix=1.0 (blue), not stale fromCol (red).
	surf.ChannelBank().SetInteractiveStateMeta(surf.ActiveMeta(), InteractiveState{})
	_, _ = surf.StepFrame(16*time.Millisecond, 64*time.Millisecond)
	if p := surf.WorkScene().Items[hOklab.Slot].Param; !almostEq32(p[1], 0, 1e-4) || !almostEq32(p[3], 1, 1e-4) {
		t.Fatalf("unhover restored %v, want live Mix blue [0 0 1]", p[1:4])
	}
}

func TestTargetShaderUniformDirectAndRebasedAcrossSegments(t *testing.T) {
	surf := NewSurface(nil, 400, 300, 1)
	ch0 := surf.CreateChannel(ChanConst, 0.1) // slot 2 -> Item.Param[2]
	ch1 := surf.CreateChannel(ChanConst, 0.2) // slot 5 -> ParamEntry.Color[1]
	ch2 := surf.CreateChannel(ChanConst, 0.3) // slot 10 -> ParamEntry.Scalars[2]

	enc := NewEncoder()
	txn := surf.BeginScene()
	txn.Gen = 1
	txn.LayoutWidth, txn.LayoutHeight, txn.Scale = 400, 300, 1
	txn.FullReplace = true
	txn.FullDamage = true
	txn.Order = []OrderEntry{{ID: 1, BaseClip: scene.ClipNone}, {ID: 2, BaseClip: scene.ClipNone}}
	enc.BeginScene(txn, true)

	// Segment 1 occupies item/param slots (with dynamic headroom) so Segment 2 must rebase both ItemSlot and TargetSlot.
	_ = enc.AllocParam(scene.ParamEntry{Color: [4]float32{9, 9, 9, 9}})
	enc.FillRect(geom.RectF{X: 0, Y: 0, W: 10, H: 10}, [4]float32{}, [4]float32{1, 1, 1, 1}, 0, scene.KindRect, scene.BucketUnified)
	enc.CommitSegment(1, 0, 0, false, true, nil)

	// Segment 2 emits KindCustom with TargetShaderUniform binds across all 3 uniform rows.
	pid := enc.AllocParam(scene.ParamEntry{
		Color:   [4]float32{1, 0, 0, 0},
		Scalars: [4]float32{2, 3, 0, 4},
	})
	dst := geom.RectF{X: 20, Y: 30, W: 120, H: 60}
	itemH := enc.EmitItem(scene.KindCustom, pid, 0, scene.PackXFFlags(0, 0),
		[4]float32{20, 30, 120, 60}, [4]float32{1, 1, 1, 1}, [4]float32{0.5, 0.6, 0, 0.8}, 0,
		[4]float32{20, 30, 140, 90}, scene.PackCustomRef(1, 0))
	enc.BindChannel(ChannelBind{TargetKind: TargetShaderUniform, Channel: ch0, UniformSlot: 2, ItemSlot: itemH.Slot, Bounds: dst})
	enc.BindChannel(ChannelBind{TargetKind: TargetShaderUniform, Channel: ch1, UniformSlot: 5, TargetSlot: uint32(pid), Bounds: dst})
	enc.BindChannel(ChannelBind{TargetKind: TargetShaderUniform, Channel: ch2, UniformSlot: 10, TargetSlot: uint32(pid), Bounds: dst})
	enc.CommitSegment(2, 20, 30, false, false, nil)
	enc.EndScene()

	surf.CommitScene(txn)
	_, _ = surf.StepFrame(16*time.Millisecond, 16*time.Millisecond)

	// Locate rebased KindCustom item and its ParamID.
	work := surf.WorkScene()
	customIdx := -1
	var customPID scene.ParamID
	for i, it := range work.Items {
		if k, p, _ := scene.UnpackItemKind(it.Kind); k == scene.KindCustom {
			customIdx = i
			customPID = p
			break
		}
	}
	if customIdx < 0 || customPID == 0 {
		t.Fatalf("KindCustom item or param not materialized")
	}
	if !almostEq32(work.Items[customIdx].Param[2], 0.1, 1e-5) ||
		!almostEq32(work.Params[customPID].Color[1], 0.2, 1e-5) ||
		!almostEq32(work.Params[customPID].Scalars[2], 0.3, 1e-5) {
		t.Fatalf("initial shader uniforms wrong: item.Param=%v param.Color=%v param.Scalars=%v",
			work.Items[customIdx].Param, work.Params[customPID].Color, work.Params[customPID].Scalars)
	}

	// Mutate channels in L1 and verify in-place updates + untouched neighbor components + Seg 1 untouched.
	surf.SetChannel(ch0, 0.77)
	surf.SetChannel(ch1, 0.88)
	surf.SetChannel(ch2, 0.99)
	_, _ = surf.StepFrame(16*time.Millisecond, 32*time.Millisecond)

	it := work.Items[customIdx]
	pe := work.Params[customPID]
	if it.Param != ([4]float32{0.5, 0.6, 0.77, 0.8}) {
		t.Fatalf("slot 0..3 update corrupted neighbors: got %v", it.Param)
	}
	if pe.Color != ([4]float32{1, 0.88, 0, 0}) {
		t.Fatalf("slot 4..7 update corrupted neighbors: got %v", pe.Color)
	}
	if pe.Scalars != ([4]float32{2, 3, 0.99, 4}) {
		t.Fatalf("slot 8..11 update corrupted neighbors: got %v", pe.Scalars)
	}
	// Verify Seg 1's ParamEntry (slot 1) was NOT clobbered by unrebased TargetSlot.
	if work.Params[1].Color != ([4]float32{9, 9, 9, 9}) {
		t.Fatalf("Seg 1 ParamEntry clobbered: got %v", work.Params[1].Color)
	}
}
