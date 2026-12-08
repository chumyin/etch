package ui

func (v *View) applyStickyOffsets() {
	if len(v.scrolls) == 0 {
		return
	}
	for id, sn := range v.scrolls {
		if sn == nil || sn.sticky == nil || id == 0 || int(id) >= len(v.headers) {
			continue
		}
		if hdr := &v.headers[id]; !hdr.isAlive() || hdr.Flags&nodeFlagCollapsed != 0 {
			continue
		}
		if dx, dy := v.resolveStickyDelta(id, sn.sticky); dx != 0 || dy != 0 {
			v.boxes[id].Rect[0] += dx
			v.boxes[id].Rect[1] += dy
			v.shiftSubtreeAbs(id, dx, dy)
		}
	}
}

func (v *View) resolveStickyDelta(id NodeID, st *StickyOpts) (dx, dy float32) {
	if st == nil || (!st.PinTop && !st.PinBottom && !st.PinLeft && !st.PinRight) {
		return 0, 0
	}
	var scrollID NodeID
	var relX, relY float32
	parent := v.headers[id].Parent
	for cur := id; cur != 0 && int(cur) < len(v.headers); cur = v.headers[cur].Parent {
		if cur != id && v.styles[cur].HasScroll {
			scrollID = cur
			break
		}
		relX += v.boxes[cur].Rect[0]
		relY += v.boxes[cur].Rect[1]
		if v.headers[cur].Flags&nodeFlagPortal != 0 {
			break
		}
	}
	if scrollID == 0 {
		return 0, 0
	}
	scrollX, scrollY := v.scrollOffsetForLayout(scrollID)
	vpW, vpH := v.boxes[scrollID].Rect[2], v.boxes[scrollID].Rect[3]
	secX, secY, secW, secH := float32(0), float32(0), max(v.boxes[scrollID].ContentW, vpW), max(v.boxes[scrollID].ContentH, vpH)
	if parent != scrollID && parent != 0 {
		secX = relX - v.boxes[id].Rect[0]
		secY = relY - v.boxes[id].Rect[1]
		secW, secH = v.boxes[parent].Rect[2], v.boxes[parent].Rect[3]
	}
	nw, nh := v.boxes[id].Rect[2], v.boxes[id].Rect[3]
	if st.PinTop {
		if minY := scrollY + st.Top; relY < minY {
			if targetY := min(minY, secY+secH-nh); targetY > relY {
				dy = targetY - relY
			}
		}
	} else if st.PinBottom {
		if maxY := scrollY + vpH - st.Bottom - nh; relY > maxY {
			if targetY := max(secY, maxY); targetY < relY {
				dy = targetY - relY
			}
		}
	}
	if st.PinLeft {
		if minX := scrollX + st.Left; relX < minX {
			if targetX := min(minX, secX+secW-nw); targetX > relX {
				dx = targetX - relX
			}
		}
	} else if st.PinRight {
		if maxX := scrollX + vpW - st.Right - nw; relX > maxX {
			if targetX := max(secX, maxX); targetX < relX {
				dx = targetX - relX
			}
		}
	}
	return dx, dy
}

func (v *View) shiftSubtreeAbs(id NodeID, dx, dy float32) {
	if id == 0 || int(id) >= len(v.headers) {
		return
	}
	v.boxes[id].AbsX += dx
	v.boxes[id].AbsY += dy
	for ch := v.headers[id].FirstChild; ch != 0; ch = v.headers[ch].NextSibling {
		if v.headers[ch].Flags&nodeFlagPortal == 0 {
			v.shiftSubtreeAbs(ch, dx, dy)
		}
	}
}
