// Isolated transient hover leasing fast path for ChannelBank.
//
// Invariants:
//   - Zero-allocation L1 hover transitions: pointer hover chains drive color, border,
//     and opacity springs directly inside GPUScene/SceneMeta without L2 re-layout or
//     channel slot allocation.
//   - Frame-stable lease matching: across SceneMeta commits, active hover leases
//     rebind by (nodeID, nodeGen, subIdx, targetKind) so ongoing springs survive
//     non-structural scene updates; stale generation mismatches are dropped and counted.
//   - Group/ancestor hover channels (TargetHoverChannel) drive L2-owned ChannelIDs via
//     hoverChanBindByNode and activeHoverChans.
package rt

import (
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/motion"
)

type hoverLease struct {
	nodeID     uint64
	nodeGen    uint32
	bindIdx    int
	subIdx     uint16
	targetKind TargetKind
	spring     motion.SpringState
	target     float32
	lastColor  [4]float32
	hasApplied bool
}

func (b *ChannelBank) reconcileHoverLeasesLocked(meta *SceneMeta) {
	kept := b.hoverLeases[:0]
	for _, hl := range b.hoverLeases {
		head, ok := b.hoverBindByNode[hl.nodeID]
		if !ok {
			continue
		}
		matchedIdx := -1
		var sub uint16
		for bi := head; bi >= 0 && bi < len(meta.ChannelBinds); bi = b.hoverBindNext[bi] {
			if meta.ChannelBinds[bi].NodeGen == hl.nodeGen {
				if sub == hl.subIdx && meta.ChannelBinds[bi].TargetKind == hl.targetKind {
					matchedIdx = bi
					break
				}
				sub++
			}
		}
		if matchedIdx < 0 {
			continue
		}
		hl.bindIdx = matchedIdx
		kept = append(kept, hl)
	}
	b.hoverLeases = kept
	if len(b.hoverChanBindByNode) == 0 {
		b.activeHoverChans = b.activeHoverChans[:0]
	} else if len(b.activeHoverChans) > 0 {
		keptActiveHover := b.activeHoverChans[:0]
		for _, nid := range b.activeHoverChans {
			if _, alive := b.hoverChanBindByNode[nid]; alive {
				keptActiveHover = append(keptActiveHover, nid)
			}
		}
		b.activeHoverChans = keptActiveHover
	}
}

// SetHoverTarget notifies L1's Transient Hover Leasing of the currently hovered node.
func (b *ChannelBank) SetHoverTarget(snap *FrameSnapshot, hoveredNode uint64, hoveredGen uint32) bool {
	if snap == nil {
		return false
	}
	meta := snap.asMeta()
	b.mu.Lock()
	defer b.mu.Unlock()
	if hoveredNode == 0 {
		return b.setHoverChainLocked(&meta, nil, hoveredGen)
	}
	var one [1]uint64
	one[0] = hoveredNode
	return b.setHoverChainLocked(&meta, one[:], hoveredGen)
}

// SetHoverChain updates Transient Hover Leasing for the top hovered node and drives
// Group/HoverFloat ChannelBinds for any node present anywhere in hoveredChain.
func (b *ChannelBank) SetHoverChain(snap *FrameSnapshot, hoveredChain []uint64) bool {
	if snap == nil {
		return false
	}
	meta := snap.asMeta()
	return b.SetHoverChainMeta(&meta, hoveredChain)
}

// SetHoverChainMeta updates Transient Hover Leasing against live SceneMeta binds.
func (b *ChannelBank) SetHoverChainMeta(meta *SceneMeta, hoveredChain []uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.setHoverChainLocked(meta, hoveredChain, 0)
}

func (b *ChannelBank) setHoverChainLocked(meta *SceneMeta, hoveredChain []uint64, hoveredGen uint32) bool {
	if meta == nil {
		return false
	}
	woke := false
	for i := range b.hoverLeases {
		hl := &b.hoverLeases[i]
		target := float32(0)
		for _, nid := range hoveredChain {
			if nid != 0 && hl.nodeID == nid {
				target = 1
				break
			}
		}
		if hl.target != target {
			hl.target = target
			hl.spring.SetTarget(float64(target), hl.spring.Spec)
			woke = true
		}
	}
	for i, nid := range hoveredChain {
		if nid == 0 {
			continue
		}
		head, ok := b.hoverBindByNode[nid]
		if !ok || head < 0 || head >= len(meta.ChannelBinds) {
			continue
		}
		already := false
		for j := range b.hoverLeases {
			if b.hoverLeases[j].nodeID == nid {
				already = true
				break
			}
		}
		if already {
			continue
		}
		var sub uint16
		for bi := head; bi >= 0 && bi < len(meta.ChannelBinds); bi = b.hoverBindNext[bi] {
			cb := meta.ChannelBinds[bi]
			if i == 0 && hoveredGen != 0 && cb.NodeGen != hoveredGen {
				b.DroppedStaleBinds++
				continue
			}
			spec := motion.SpringSpec{Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping), Mass: float64(cb.SpringMass)}
			if spec.Stiffness <= 0 {
				spec = motion.SpringSpec{Instant: true}
			}
			sp := motion.NewSpringState(0, spec)
			sp.SetTarget(1, spec)
			b.hoverLeases = append(b.hoverLeases, hoverLease{
				nodeID: nid, nodeGen: cb.NodeGen, bindIdx: bi, subIdx: sub, targetKind: cb.TargetKind,
				spring: sp, target: 1, lastColor: cb.FromColor,
			})
			sub++
			woke = true
		}
	}
	b.ActiveHoverLeases = len(b.hoverLeases)

	if len(b.hoverChanBindByNode) > 0 {
		keptActive := b.activeHoverChans[:0]
		for _, nid := range b.activeHoverChans {
			if slices.Contains(hoveredChain, nid) {
				keptActive = append(keptActive, nid)
				continue
			}
			if bindIdx, ok := b.hoverChanBindByNode[nid]; ok && bindIdx < len(meta.ChannelBinds) {
				b.driveHoverChannel(&meta.ChannelBinds[bindIdx], false)
				woke = true
			}
		}
		b.activeHoverChans = keptActive
		for _, nid := range hoveredChain {
			if nid == 0 {
				continue
			}
			bindIdx, ok := b.hoverChanBindByNode[nid]
			if !ok || bindIdx >= len(meta.ChannelBinds) {
				continue
			}
			if !slices.Contains(b.activeHoverChans, nid) {
				b.activeHoverChans = append(b.activeHoverChans, nid)
				b.driveHoverChannel(&meta.ChannelBinds[bindIdx], true)
				woke = true
			}
		}
	}
	return woke
}

func (b *ChannelBank) driveHoverChannel(cb *ChannelBind, hovered bool) {
	target := float32(0)
	if hovered {
		target = 1
	}
	if cb.SpringStiffness <= 0 {
		b.setLocked(cb.Channel, target)
		return
	}
	b.animateLocked(cb.Channel, target, AnimSpec{
		Kind:   ChanSpring,
		Spring: motion.SpringSpec{Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping), Mass: float64(cb.SpringMass)},
	})
}

func (b *ChannelBank) stepHoverLeasesLocked(dtSec float64, reducedMotion bool) bool {
	stillActive := false
	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.spring.Active {
			hl.spring.Step(dtSec, reducedMotion)
		}
		if hl.target == 0 && !hl.spring.Active && hl.spring.Value <= 1e-4 && !hl.hasApplied {
			continue
		}
		if hl.spring.Active {
			stillActive = true
		}
		keptHover = append(keptHover, hl)
	}
	b.hoverLeases = keptHover
	b.ActiveHoverLeases = len(b.hoverLeases)
	return stillActive
}

func (b *ChannelBank) applyHoverLeases(meta *SceneMeta, work *scene.GPUScene, grid *DirtyGrid) (mutated int, damage geom.RectF) {
	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.bindIdx < len(meta.ChannelBinds) {
			cb := meta.ChannelBinds[hl.bindIdx]
			if hl.nodeGen != cb.NodeGen {
				b.DroppedStaleBinds++
			} else {
				hv := float32(min(max(hl.spring.Value, 0), 1))
				switch cb.TargetKind {
				case TargetBorderColor:
					col := mix4(cb.FromColor, cb.ToColor, hv)
					if !hl.hasApplied || col != hl.lastColor {
						hl.lastColor, hl.hasApplied = col, true
						if int(cb.ItemSlot) < len(work.Items) {
							it := &work.Items[cb.ItemSlot]
							it.Param[1], it.Param[2], it.Param[3] = col[0], col[1], col[2]
							k, pid, _ := scene.UnpackItemKind(it.Kind)
							it.Kind = scene.PackItemKind(k, pid, scene.PackBorderAlpha(col[3]))
							b.emitItemPatch(work, cb.ItemSlot)
							mutated++
							damage = projectSceneDamage(work, grid, damage, bindItemXF(work, &cb), cb.Bounds)
						}
					}
				case TargetLayerOpacity:
					opVal := min(max(cb.FromScalar[0]+(cb.ToScalar[0]-cb.FromScalar[0])*hv, 0), 1)
					valVec := [4]float32{opVal}
					if !hl.hasApplied || valVec != hl.lastColor {
						hl.lastColor, hl.hasApplied = valVec, true
						if int(cb.TargetSlot) < len(work.LayerOps) && work.LayerOps[cb.TargetSlot].Opacity != opVal {
							work.LayerOps[cb.TargetSlot].Opacity = opVal
							mutated++
							dmg := work.LayerOps[cb.TargetSlot].Bounds
							if dmg.W <= 0 || dmg.H <= 0 {
								damage = projectSceneDamage(work, grid, damage, cb.ParentXF, cb.Bounds)
							} else {
								damage = markSceneDamage(grid, damage, dmg)
							}
						}
					}
				default:
					col := mix4(cb.FromColor, cb.ToColor, hv)
					if !hl.hasApplied || col != hl.lastColor {
						hl.lastColor, hl.hasApplied = col, true
						if int(cb.ItemSlot) < len(work.Items) {
							work.Items[cb.ItemSlot].Color0 = col
							b.emitItemPatch(work, cb.ItemSlot)
							mutated++
							damage = projectSceneDamage(work, grid, damage, bindItemXF(work, &cb), cb.Bounds)
						}
					}
				}
			}
		}
		if hl.target == 0 && !hl.spring.Active && hl.spring.Value <= 1e-4 {
			continue
		}
		keptHover = append(keptHover, hl)
	}
	b.hoverLeases = keptHover
	b.ActiveHoverLeases = len(b.hoverLeases)
	return mutated, damage
}

// ReapplyActiveLeases marks active hover/direct binds to re-apply over freshly patched scene items.
func (b *ChannelBank) ReapplyActiveLeases() {
	b.mu.Lock()
	for i := range b.hoverLeases {
		b.hoverLeases[i].hasApplied = false
	}
	b.boundApplied = false
	b.mu.Unlock()
}
