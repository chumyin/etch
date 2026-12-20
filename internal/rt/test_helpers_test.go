package rt

import (
	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/gfx/scene"
)

func testBuildScene(gen uint64, w, h, scale float32, clearColor [4]float32, opaque bool, build func(*Encoder)) (*scene.GPUScene, *SceneMeta) {
	var store SceneStore
	var work scene.GPUScene
	var meta SceneMeta
	enc := NewEncoder()
	txn := store.BeginTxn(nil)
	txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.Opaque, txn.FullReplace = gen, w, h, scale, clearColor, opaque, true
	enc.BeginScene(txn, true)
	if build != nil {
		build(enc)
	}
	devOn := enc.seg != nil && len(enc.seg.DevItemToNode) > 0
	enc.CommitSegment(1, 0, 0, devOn, false, nil)
	enc.EndScene()
	store.ApplyTxn(txn, &work, &meta, nil, nil, nil, false)
	return &work, &meta
}

func testCommitSurface(surf *Surface, segID SegmentID, gen uint64, w, h, scale float32, clearColor [4]float32, opaque bool, build func(*Encoder)) CommitResult {
	enc := NewEncoder()
	txn := surf.BeginScene()
	txn.Gen, txn.LayoutWidth, txn.LayoutHeight, txn.Scale, txn.ClearColor, txn.Opaque, txn.FullReplace = gen, w, h, scale, clearColor, opaque, true
	enc.BeginScene(txn, true)
	if build != nil {
		build(enc)
	}
	devOn := enc.seg != nil && len(enc.seg.DevItemToNode) > 0
	enc.CommitSegment(segID, 0, 0, devOn, false, nil)
	enc.EndScene()
	return surf.CommitScene(txn)
}

func testBindHoverColor(enc *Encoder, item ItemHandle, nodeID uint64, nodeGen uint32, baseColor, hoverColor [4]float32, bounds geom.RectF, stiffness, damping float32) {
	if stiffness > 0 && damping <= 0 {
		damping = 34
	}
	enc.BindChannel(ChannelBind{
		TargetKind: TargetParamColor, EventMask: EventHover, ItemSlot: item.Slot,
		NodeID: nodeID, NodeGen: nodeGen,
		FromColor: baseColor, ToColor: hoverColor,
		SpringStiffness: stiffness, SpringDamping: damping, SpringMass: 1, Bounds: bounds,
	})
}

func testSetHoverTarget(b *ChannelBank, meta *SceneMeta, hoveredNode uint64, hoveredGen uint32) bool {
	if hoveredNode == 0 {
		return b.SetInteractiveStateMeta(meta, InteractiveState{HoveredGen: hoveredGen})
	}
	var one [1]uint64
	one[0] = hoveredNode
	return b.SetInteractiveStateMeta(meta, InteractiveState{HoveredChain: one[:], HoveredGen: hoveredGen})
}
