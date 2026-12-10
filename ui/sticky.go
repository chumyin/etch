package ui

func (v *View) resolveStickyClamp(id NodeID, st StickyOpts) (
	scrollID NodeID,
	hasX bool, offX, minDX, maxDX float32,
	hasY bool, offY, minDY, maxDY float32,
) {
	if (!st.PinTop && !st.PinBottom && !st.PinLeft && !st.PinRight) || id == 0 || int(id) >= v.nodeLen() {
		return 0, false, 0, 0, 0, false, 0, 0, 0
	}
	var relX, relY float32
	parent := v.hdr(id).Parent
	for cur := id; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if cur != id && v.sty(cur).HasScroll {
			scrollID = cur
			break
		}
		relX += v.box(cur).Rect[0]
		relY += v.box(cur).Rect[1]
		if v.hdr(cur).Flags&nodeFlagPortal != 0 {
			break
		}
	}
	if scrollID == 0 {
		return 0, false, 0, 0, 0, false, 0, 0, 0
	}
	vpW, vpH := v.box(scrollID).Rect[2], v.box(scrollID).Rect[3]
	secX, secY, secW, secH := float32(0), float32(0), max(v.box(scrollID).ContentW, vpW), max(v.box(scrollID).ContentH, vpH)
	if parent != scrollID && parent != 0 {
		secX = relX - v.box(id).Rect[0]
		secY = relY - v.box(id).Rect[1]
		secW, secH = v.box(parent).Rect[2], v.box(parent).Rect[3]
	}
	nw, nh := v.box(id).Rect[2], v.box(id).Rect[3]
	if st.PinTop {
		hasY = true
		offY = st.Top - relY
		minDY = 0
		maxDY = max(secY+secH-nh-relY, 0)
	} else if st.PinBottom {
		hasY = true
		offY = vpH - st.Bottom - nh - relY
		minDY = min(secY-relY, 0)
		maxDY = 0
	}
	if st.PinLeft {
		hasX = true
		offX = st.Left - relX
		minDX = 0
		maxDX = max(secX+secW-nw-relX, 0)
	} else if st.PinRight {
		hasX = true
		offX = vpW - st.Right - nw - relX
		minDX = min(secX-relX, 0)
		maxDX = 0
	}
	return scrollID, hasX, offX, minDX, maxDX, hasY, offY, minDY, maxDY
}
