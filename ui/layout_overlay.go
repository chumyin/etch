package ui

func (v *View) layoutFloats(parent NodeID, parentW, parentH float32, rtl bool) {
	pSt := &v.styles[parent]
	mainAl, crossAl := pSt.MainAlign, pSt.CrossAlign

	vpW, vpH := float32(v.lastResizeVP.W), float32(v.lastResizeVP.H)
	if vpW <= 0 && v.surf != nil {
		vp := v.surf.DIPViewport()
		vpW, vpH = float32(vp.W), float32(vp.H)
	}
	if vpW <= 0 {
		vpW = parentW
	}
	if vpH <= 0 {
		vpH = parentH
	}

	for ch := v.headers[parent].FirstChild; ch != 0; ch = v.headers[ch].NextSibling {
		chHdr := &v.headers[ch]
		if chHdr.Flags&nodeFlagFloat == 0 {
			if chHdr.Kind == nodeScope && chHdr.Flags&nodeFlagCollapsed == 0 && v.isEffectiveFloat(ch) {
				v.layoutNodeAt(ch, 0, 0, parentW, parentH, true, true, false, rtl)
			}
			continue
		}
		if chHdr.Flags&nodeFlagCollapsed != 0 {
			v.layoutNodeAt(ch, 0, 0, 0, 0, true, true, true, rtl)
			continue
		}
		if chHdr.Flags&nodeFlagAnchor != 0 {
			v.layoutNodeAt(ch, v.boxes[ch].Rect[0], v.boxes[ch].Rect[1], vpW, vpH, false, false, false, rtl)
			continue
		}

		chSt := &v.styles[ch]
		m := chSt.InsetMask
		hasT, hasR, hasB, hasL := m&1 != 0, m&2 != 0, m&4 != 0, m&8 != 0
		inT, inR, inB, inL := chSt.Inset.Top, chSt.Inset.Right, chSt.Inset.Bottom, chSt.Inset.Left

		boxW, boxH := parentW, parentH
		var offX, offY float32
		if chHdr.Flags&nodeFlagPortal != 0 && (hasT || hasR || hasB || hasL) {
			boxW, boxH = vpW, vpH
			pwx, pwy := v.nodeWorldOrigin(parent)
			offX, offY = -pwx, -pwy
		}
		availW, availH := boxW, boxH
		if hasL || hasR {
			availW = max(boxW-inL-inR, 0)
		}
		if hasT || hasB {
			availH = max(boxH-inT-inB, 0)
		}

		v.layoutNodeAt(ch, 0, 0, availW, availH, hasL && hasR, hasT && hasB, false, rtl)
		chSt = &v.styles[ch]
		cw, chSz := v.boxes[ch].Rect[2], v.boxes[ch].Rect[3]

		var fx, fy float32
		if hasL {
			fx = offX + inL
		} else if hasR {
			fx = offX + boxW - inR - cw
		} else if v.headers[ch].Flags&nodeFlagExplicitPos != 0 {
			fx = v.boxes[ch].Rect[0]
		} else {
			axH := mainAl
			if chSt.HasAlignSelf {
				axH = chSt.AlignSelf
			}
			fx = crossAlignOffset(flipRTLAlign(axH, rtl), cw, parentW)
		}

		if hasT {
			fy = offY + inT
		} else if hasB {
			fy = offY + boxH - inB - chSz
		} else if v.headers[ch].Flags&nodeFlagExplicitPos != 0 {
			fy = v.boxes[ch].Rect[1]
		} else {
			axV := crossAl
			if chSt.HasAlignSelf {
				axV = chSt.AlignSelf
			}
			fy = crossAlignOffset(axV, chSz, parentH)
		}

		v.boxes[ch].Rect[0], v.boxes[ch].Rect[1] = fx, fy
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
	default:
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
		return wx, wy
	}
	effAlign, effCross := align, crossOff
	if rtl {
		effCross = -crossOff
		if align == AnchorStart {
			effAlign = AnchorEnd
		} else if align == AnchorEnd {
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
	return wx, wy
}

func anchorAxisOverflow(side AnchorSide, wx, wy, aw, ah, m, vpW, vpH float32) float32 {
	if side == AnchorLeft || side == AnchorRight {
		return max((wx+aw)-(vpW-m), 0) + max(m-wx, 0)
	}
	return max((wy+ah)-(vpH-m), 0) + max(m-wy, 0)
}

func oppositeAnchorSide(side AnchorSide) AnchorSide {
	if side == AnchorBottom {
		return AnchorTop
	}
	if side == AnchorTop {
		return AnchorBottom
	}
	if side == AnchorLeft {
		return AnchorRight
	}
	if side == AnchorRight {
		return AnchorLeft
	}
	return AnchorTop
}

func (v *View) nodeWorldOrigin(id NodeID) (wx, wy float32) {
	for cur := id; cur != 0 && int(cur) < len(v.headers); cur = v.headers[cur].Parent {
		wx += v.boxes[cur].Rect[0]
		wy += v.boxes[cur].Rect[1]
		if p := v.headers[cur].Parent; p != 0 && int(p) < len(v.headers) &&
			v.headers[cur].Flags&nodeFlagPortal == 0 && v.styles[p].HasScroll {
			sx, sy := v.scrollOffsetForLayout(p)
			wx, wy = wx-sx, wy-sy
		}
	}
	return wx, wy
}

func (v *View) resolveAnchors(vpW, vpH float32) {
	for aid, anc := range v.anchors {
		if aid == 0 || int(aid) >= len(v.headers) || !v.headers[aid].isAlive() ||
			v.headers[aid].Flags&nodeFlagCollapsed != 0 || anc.target == nil {
			continue
		}
		tid := anc.target.nodeID()
		if tid == 0 || int(tid) >= len(v.headers) || !v.headers[tid].isAlive() || v.headers[tid].Flags&nodeFlagCollapsed != 0 {
			continue
		}
		tx, ty := v.nodeWorldOrigin(tid)
		tw, th := v.boxes[tid].Rect[2], v.boxes[tid].Rect[3]
		aw, ah := v.boxes[aid].Rect[2], v.boxes[aid].Rect[3]
		rtl := v.effectiveDir(aid) == DirRTL
		if !rtl && v.headers[aid].Dir == DirAuto && v.headers[aid].Flags&nodeFlagPortal != 0 {
			rtl = v.effectiveDir(tid) == DirRTL
		}
		wx, wy := computeAnchorWorldPos(anc.opts.Side, anc.opts.Align, tx, ty, tw, th, aw, ah, anc.opts.Offset, anc.opts.CrossOffset, rtl)
		m := max(anc.opts.Margin, 0)
		if !anc.opts.NoFlip {
			if over := anchorAxisOverflow(anc.opts.Side, wx, wy, aw, ah, m, vpW, vpH); over > 0 {
				opp := oppositeAnchorSide(anc.opts.Side)
				ox, oy := computeAnchorWorldPos(opp, anc.opts.Align, tx, ty, tw, th, aw, ah, anc.opts.Offset, anc.opts.CrossOffset, rtl)
				if anchorAxisOverflow(opp, ox, oy, aw, ah, m, vpW, vpH) < over {
					wx, wy = ox, oy
				}
			}
		}
		if !anc.opts.NoClamp {
			wx = min(max(wx, m), max(vpW-m-aw, m))
			wy = min(max(wy, m), max(vpH-m-ah, m))
		}
		var px0, py0 float32
		if p := v.headers[aid].Parent; p != 0 {
			px0, py0 = v.nodeWorldOrigin(p)
		}
		v.boxes[aid].Rect[0], v.boxes[aid].Rect[1] = wx-px0, wy-py0
	}
}
