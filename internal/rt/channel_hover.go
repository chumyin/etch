// Isolated transient hover leasing fast path for ChannelBank.
package rt

import (
	"slices"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/motion"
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
		if matchedIdx >= 0 {
			hl.bindIdx = matchedIdx
			kept = append(kept, hl)
		}
	}
	b.hoverLeases = kept
	if len(b.hoverChanBindByNode) == 0 {
		b.activeHoverChans = b.activeHoverChans[:0]
	} else if len(b.activeHoverChans) > 0 {
		keptActive := b.activeHoverChans[:0]
		for _, nid := range b.activeHoverChans {
			if _, alive := b.hoverChanBindByNode[nid]; alive {
				keptActive = append(keptActive, nid)
			}
		}
		b.activeHoverChans = keptActive
	}
}

// SetHoverChainMeta updates Transient Hover Leasing against live SceneMeta binds.
func (b *ChannelBank) SetHoverChainMeta(meta *SceneMeta, hoveredChain []uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.setHoverChainLocked(meta, hoveredChain, 0)
}

func hoverSpringSpec(cb *ChannelBind, entering bool) motion.SpringSpec {
	if !entering && cb.HasOutSpring {
		if cb.OutSpringInstant || cb.OutSpringStiffness <= 0 {
			return motion.SpringSpec{Instant: true}
		}
		return motion.SpringSpec{
			Stiffness: float64(cb.OutSpringStiffness), Damping: float64(cb.OutSpringDamping),
			Mass: float64(cb.OutSpringMass), SettleEps: float64(cb.OutSpringSettleEps), VelocityEps: float64(cb.OutSpringVelEps),
		}
	}
	if cb.SpringStiffness <= 0 {
		return motion.SpringSpec{Instant: true}
	}
	return motion.SpringSpec{
		Stiffness: float64(cb.SpringStiffness), Damping: float64(cb.SpringDamping),
		Mass: float64(cb.SpringMass), SettleEps: float64(cb.SpringSettleEps), VelocityEps: float64(cb.SpringVelocityEps),
	}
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
			sp := hl.spring.Spec()
			if hl.bindIdx >= 0 && hl.bindIdx < len(meta.ChannelBinds) {
				sp = hoverSpringSpec(&meta.ChannelBinds[hl.bindIdx], target > 0)
			}
			hl.spring.SetTarget(float64(target), sp)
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
		if slices.ContainsFunc(b.hoverLeases, func(hl hoverLease) bool { return hl.nodeID == nid }) {
			continue
		}
		var sub uint16
		for bi := head; bi >= 0 && bi < len(meta.ChannelBinds); bi = b.hoverBindNext[bi] {
			cb := meta.ChannelBinds[bi]
			if i == 0 && hoveredGen != 0 && cb.NodeGen != hoveredGen {
				b.DroppedStaleBinds++
				continue
			}
			spec := hoverSpringSpec(&cb, true)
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
			if bindIdx, ok := b.hoverChanBindByNode[nid]; ok && bindIdx < len(meta.ChannelBinds) && !slices.Contains(b.activeHoverChans, nid) {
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
	if spec := hoverSpringSpec(cb, hovered); spec.Instant {
		b.setLocked(cb.Channel, target)
	} else {
		b.animateLocked(cb.Channel, target, AnimSpec{Kind: ChanSpring, Spring: spec})
	}
}

func (b *ChannelBank) stepHoverLeasesLocked(dt time.Duration, reducedMotion bool) bool {
	stillActive := false
	keptHover := b.hoverLeases[:0]
	for i := range b.hoverLeases {
		hl := b.hoverLeases[i]
		if hl.spring.Active() {
			hl.spring.Step(dt, reducedMotion)
		}
		if hl.target == 0 && !hl.spring.Active() && hl.spring.Value() <= 1e-4 && !hl.hasApplied {
			continue
		}
		stillActive = stillActive || hl.spring.Active()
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
			} else if cb.SuppressHover {
				hl.hasApplied = false
			} else {
				hv := float32(min(max(hl.spring.Value(), 0), 1))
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
					if valVec := [4]float32{opVal}; !hl.hasApplied || valVec != hl.lastColor {
						hl.lastColor, hl.hasApplied = valVec, true
						if int(cb.TargetSlot) < len(work.LayerOps) && work.LayerOps[cb.TargetSlot].Opacity != opVal {
							work.LayerOps[cb.TargetSlot].Opacity = opVal
							mutated++
							if dmg := work.LayerOps[cb.TargetSlot].Bounds; dmg.W > 0 && dmg.H > 0 {
								damage = markSceneDamage(grid, damage, dmg)
							} else {
								damage = projectSceneDamage(work, grid, damage, cb.ParentXF, cb.Bounds)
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
		if hl.target == 0 && !hl.spring.Active() && hl.spring.Value() <= 1e-4 {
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
