package rt

import "github.com/ekesti/etch/internal/gfx/scene"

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

func testSetHoverTarget(b *ChannelBank, meta *SceneMeta, hoveredNode uint64, hoveredGen uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if hoveredNode == 0 {
		return b.setHoverChainLocked(meta, nil, hoveredGen)
	}
	var one [1]uint64
	one[0] = hoveredNode
	return b.setHoverChainLocked(meta, one[:], hoveredGen)
}
