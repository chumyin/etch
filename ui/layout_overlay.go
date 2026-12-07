package ui

import "fmt"

func (v *View) layoutFloats(parent NodeID, parentW, parentH float32, rtl bool) {
	mainAl := v.nodes[parent].mainAlign()
	crossAl := v.nodes[parent].crossAlign()

	vpW, vpH := v.lastLayoutW, v.lastLayoutH
	if vpW <= 0 {
		vpW = parentW
	}
	if vpH <= 0 {
		vpH = parentH
	}

	for ch := v.nodes[parent].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		cn := &v.nodes[ch]
		if !cn.isFloat() {
			if cn.kind == nodeScope && !cn.isCollapsed() && v.isEffectiveFloat(ch) {
				prevRect := cn.rect
				v.layoutNodeAt(ch, 0, 0, parentW, parentH, true, true, false, rtl)
				cn = &v.nodes[ch]
				if cn.rect != prevRect {
					v.markNodeDirty(ch, nodeDirtyCommit)
				}
			}
			continue
		}
		if cn.isCollapsed() {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}

		clIdx := cn.coldLayout
		if clIdx != 0 && v.coldLayouts[clIdx].anchorIdx != 0 {
			// Anchor-positioned float measures against viewport bounds; resolveAnchors places it.
			prevX, prevY := cn.rect[0], cn.rect[1]
			v.layoutNodeAt(ch, prevX, prevY, vpW, vpH, false, false, false, rtl)
			continue
		}

		var hasT, hasR, hasB, hasL bool
		var inT, inR, inB, inL float32
		if clIdx != 0 {
			if exIdx := v.coldLayouts[clIdx].extraIdx; exIdx != 0 {
				ex := &v.coldLayoutExtras[exIdx]
				hasT = ex.flags&extraFlagInsetTop != 0
				hasR = ex.flags&extraFlagInsetRight != 0
				hasB = ex.flags&extraFlagInsetBottom != 0
				hasL = ex.flags&extraFlagInsetLeft != 0
				inT, inR, inB, inL = ex.inset.Top, ex.inset.Right, ex.inset.Bottom, ex.inset.Left
			}
		}

		availW := max(parentW-inL-inR, 0)
		availH := max(parentH-inT-inB, 0)
		stretchW := hasL && hasR
		stretchH := hasT && hasB
		boxW, boxH := parentW, parentH
		offX, offY := float32(0), float32(0)
		isPortalFloat := len(v.portalStack) > 0 && v.isPortalNode(ch) && (hasT || hasR || hasB || hasL)
		if isPortalFloat {
			boxW, boxH = vpW, vpH
			pwx, pwy := v.nodeWorldOrigin(parent)
			offX, offY = -pwx, -pwy
			availW = max(vpW-inL-inR, 0)
			availH = max(vpH-inT-inB, 0)
		}
		if !hasL && !hasR {
			availW = boxW
		}
		if !hasT && !hasB {
			availH = boxH
		}

		prevRect := cn.rect
		v.layoutNodeAt(ch, 0, 0, availW, availH, stretchW, stretchH, false, rtl)
		cn = &v.nodes[ch]
		cw, chSz := cn.rect[2], cn.rect[3]

		var fx, fy float32
		if hasL {
			fx = offX + inL
		} else if hasR {
			fx = offX + boxW - inR - cw
		} else if cn.flags&nodeFlagExplicitPos != 0 && cn.coldLayout != 0 {
			fx = v.coldLayouts[cn.coldLayout].posX
		} else {
			axH := mainAl
			if sa, ok := cn.alignSelf(); ok {
				axH = sa
			}
			if rtl {
				switch axH {
				case AlignStart:
					axH = AlignEnd
				case AlignEnd:
					axH = AlignStart
				}
			}
			switch axH {
			case AlignCenter:
				fx = (parentW - cw) * 0.5
			case AlignEnd:
				fx = parentW - cw
			}
		}

		if hasT {
			fy = offY + inT
		} else if hasB {
			fy = offY + boxH - inB - chSz
		} else if cn.flags&nodeFlagExplicitPos != 0 && cn.coldLayout != 0 {
			fy = v.coldLayouts[cn.coldLayout].posY
		} else {
			axV := crossAl
			if sa, ok := cn.alignSelf(); ok {
				axV = sa
			}
			switch axV {
			case AlignCenter:
				fy = (parentH - chSz) * 0.5
			case AlignEnd:
				fy = parentH - chSz
			}
		}

		cn.rect[0] = fx
		cn.rect[1] = fy
		if cn.rect != prevRect {
			v.markNodeDirty(ch, nodeDirtyCommit)
		}
	}
}

func computeAnchorWorldPos(side AnchorSide, align AnchorAlign, tx, ty, tw, th, aw, ah, off, crossOff float32, rtl bool) (wx, wy float32) {
	switch side {
	case AnchorTop:
		wy = ty - ah - off
	case AnchorLeft:
		wx = tx - aw - off
	case AnchorRight:
		wx = tx + tw + off
	default: // AnchorBottom
		wy = ty + th + off
	}

	if side == AnchorLeft || side == AnchorRight {
		switch align {
		case AnchorCenter:
			wy = ty + (th-ah)*0.5 + crossOff
		case AnchorEnd:
			wy = ty + th - ah + crossOff
		default:
			wy = ty + crossOff
		}
	} else {
		effAlign := align
		effCross := crossOff
		if rtl {
			effCross = -crossOff
			switch align {
			case AnchorStart:
				effAlign = AnchorEnd
			case AnchorEnd:
				effAlign = AnchorStart
			}
		}
		switch effAlign {
		case AnchorCenter:
			wx = tx + (tw-aw)*0.5 + effCross
		case AnchorEnd:
			wx = tx + tw - aw + effCross
		default:
			wx = tx + effCross
		}
	}
	return wx, wy
}

func anchorAxisOverflow(side AnchorSide, wx, wy, aw, ah, m, vpW, vpH float32) float32 {
	if side == AnchorLeft || side == AnchorRight {
		return max((wx+aw)-(vpW-m), 0) + max(m-wx, 0)
	}
	return max((wy+ah)-(vpH-m), 0) + max(m-wy, 0)
}

func oppositeAnchorSide(side AnchorSide) AnchorSide {
	switch side {
	case AnchorBottom:
		return AnchorTop
	case AnchorTop:
		return AnchorBottom
	case AnchorLeft:
		return AnchorRight
	case AnchorRight:
		return AnchorLeft
	default:
		return AnchorTop
	}
}

func (v *View) nodeWorldOrigin(id NodeID) (wx, wy float32) {
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		wx += v.nodes[cur].rect[0]
		wy += v.nodes[cur].rect[1]
		if p := v.nodes[cur].parent; p != 0 && !v.isPortalNode(cur) && v.nodes[p].layoutFlags&layoutFlagScroll != 0 {
			sx, sy := v.nodeScrollOffset(p)
			wx -= sx
			wy -= sy
		}
	}
	return wx, wy
}

func (v *View) resolveAnchorTargetID(idx int) NodeID {
	if idx <= 0 || idx >= len(v.coldAnchors) {
		return 0
	}
	if idx < len(v.coldAnchorRefs) && v.coldAnchorRefs[idx] != nil {
		return v.coldAnchorRefs[idx].nodeID()
	}
	if v.keyToNode != nil {
		return v.keyToNode[v.coldAnchors[idx].targetKey]
	}
	return 0
}

func (v *View) resolveAnchors(vpW, vpH float32) {
	if len(v.coldAnchors) <= 1 {
		return
	}
	for i := 1; i < len(v.coldAnchors); i++ {
		anc := &v.coldAnchors[i]
		aid := anc.node
		if aid == 0 || int(aid) >= len(v.nodes) || !v.nodes[aid].isAlive() || v.nodes[aid].isCollapsed() {
			continue
		}
		tid := v.resolveAnchorTargetID(i)
		if tid == 0 || int(tid) >= len(v.nodes) || !v.nodes[tid].isAlive() {
			if v.dev != nil {
				dedup := fmt.Sprintf("aid=%d:k=%d", aid, anc.targetKey)
				detail := fmt.Sprintf("AnchorTo on node #%d targets missing or unmounted key %d", aid, anc.targetKey)
				if i < len(v.coldAnchorRefs) && v.coldAnchorRefs[i] != nil {
					dedup = fmt.Sprintf("aid=%d:ref=%p", aid, v.coldAnchorRefs[i])
					detail = fmt.Sprintf("AnchorTo on node #%d targets missing or unmounted ui.Ref", aid)
				}
				v.emitDevWarning("anchor_missing", "warning",
					dedup, detail,
					"ensure the anchor target stays mounted while this anchored node/portal is visible",
					aid, 0, v.nodeCallsite(aid))
			}
			continue
		}
		if v.dev != nil {
			if tid == aid {
				v.emitDevWarning("anchor_cycle", "warning",
					fmt.Sprintf("self=%d", aid),
					fmt.Sprintf("AnchorTo self-cycle on node #%d", aid),
					"do not anchor a node to itself",
					aid, 0, v.nodeCallsite(aid))
				continue
			}
			if tcl := v.nodes[tid].coldLayout; tcl != 0 {
				if ta := v.coldLayouts[tcl].anchorIdx; ta != 0 && int(ta) < len(v.coldAnchors) {
					if v.resolveAnchorTargetID(int(ta)) == aid {
						lo, hi := min(aid, tid), max(aid, tid)
						v.emitDevWarning("anchor_cycle", "warning",
							fmt.Sprintf("pair=%d:%d", lo, hi),
							fmt.Sprintf("mutual AnchorTo cycle between nodes #%d and #%d", aid, tid),
							"break the mutual AnchorTo cycle between paired elements",
							aid, 0, v.nodeCallsite(aid))
						continue
					}
				}
			}
		}

		tx, ty := v.nodeWorldOrigin(tid)
		tw, th := v.nodes[tid].rect[2], v.nodes[tid].rect[3]
		aw, ah := v.nodes[aid].rect[2], v.nodes[aid].rect[3]

		rtl := v.effectiveDir(aid) == DirRTL
		if !rtl && v.nodes[aid].dir() == DirAuto && v.isPortalNode(aid) {
			rtl = v.effectiveDir(tid) == DirRTL
		}
		wx, wy := computeAnchorWorldPos(anc.side, anc.align, tx, ty, tw, th, aw, ah, anc.offset, anc.crossOffset, rtl)
		m := max(anc.margin, 0)
		if anc.flags&anchorFlagNoFlip == 0 {
			over := anchorAxisOverflow(anc.side, wx, wy, aw, ah, m, vpW, vpH)
			if over > 0 {
				opp := oppositeAnchorSide(anc.side)
				ox, oy := computeAnchorWorldPos(opp, anc.align, tx, ty, tw, th, aw, ah, anc.offset, anc.crossOffset, rtl)
				if anchorAxisOverflow(opp, ox, oy, aw, ah, m, vpW, vpH) < over {
					wx, wy = ox, oy
				}
			}
		}
		if anc.flags&anchorFlagNoClamp == 0 {
			maxX := max(vpW-m-aw, m)
			maxY := max(vpH-m-ah, m)
			wx = min(max(wx, m), maxX)
			wy = min(max(wy, m), maxY)
		}

		var px0, py0 float32
		if p := v.nodes[aid].parent; p != 0 {
			px0, py0 = v.nodeWorldOrigin(p)
		}
		nx := wx - px0
		ny := wy - py0
		an := &v.nodes[aid]
		if an.rect[0] != nx || an.rect[1] != ny {
			an.rect[0] = nx
			an.rect[1] = ny
			v.markNodeDirty(aid, nodeDirtyCommit)
		}
	}
}
