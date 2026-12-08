package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/binding"
)

func (v *View) allocColdSticky(cl *coldLayout) *coldSticky {
	if cl.stickyIdx != 0 {
		return &v.coldStickies[cl.stickyIdx]
	}
	var idx uint32
	if c := len(v.freeStickies); c > 0 {
		idx = v.freeStickies[c-1]
		v.freeStickies = v.freeStickies[:c-1]
	} else {
		idx = uint32(len(v.coldStickies))
		v.coldStickies = append(v.coldStickies, coldSticky{})
	}
	v.coldStickies[idx] = coldSticky{}
	cl.stickyIdx = idx
	return &v.coldStickies[idx]
}

func (v *View) cleanupStickyStructLinks(st *coldSticky) {
	if v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			if st.linkX != 0 {
				tbl.FreeLink(st.linkX)
			}
			if st.linkY != 0 {
				tbl.FreeLink(st.linkY)
			}
			if st.layerBind != 0 {
				tbl.FreeLayerBinding(st.layerBind)
			}
		}
	}
	st.linkX = 0
	st.linkY = 0
	st.layerBind = 0
}

func (v *View) cleanupStickyLinks(clIdx uint32) {
	if clIdx == 0 || int(clIdx) >= v.coldLayouts.len() {
		return
	}
	cl := v.coldLayouts.at(int(clIdx))
	if cl.stickyIdx == 0 {
		return
	}
	v.cleanupStickyStructLinks(&v.coldStickies[cl.stickyIdx])
}

func (v *View) freeColdSticky(cl *coldLayout) {
	if cl.stickyIdx == 0 {
		return
	}
	idx := cl.stickyIdx
	st := &v.coldStickies[idx]
	v.cleanupStickyStructLinks(st)
	*st = coldSticky{}
	v.freeStickies = append(v.freeStickies, idx)
	cl.stickyIdx = 0
}

func (v *View) attachStickyFacet(id NodeID, opts StickyOpts) {
	v.markDeferBlockerSubtree(id)
	n := v.nodes.at(int(id))
	var flags uint8 = stickyActive
	if opts.PinTop {
		flags |= stickyPinTop
	}
	if opts.PinBottom {
		flags |= stickyPinBottom
	}
	if opts.PinLeft {
		flags |= stickyPinLeft
	}
	if opts.PinRight {
		flags |= stickyPinRight
	}
	st := v.allocColdSticky(v.allocColdLayout(n))
	if st.top != opts.Top || st.bottom != opts.Bottom || st.left != opts.Left || st.right != opts.Right || st.flags != flags {
		st.top = opts.Top
		st.bottom = opts.Bottom
		st.left = opts.Left
		st.right = opts.Right
		st.flags = flags
		v.markNodeDirty(id, nodeDirtyCommit)
	}
}

func (v *View) syncStickyLinks(id NodeID, sx, sy float32) {
	n := v.nodes.at(int(id))
	if n.coldLayout == 0 || n.layer == 0 || v.surf == nil {
		return
	}
	cl := v.coldLayouts.at(int(n.coldLayout))
	if cl.stickyIdx == 0 {
		return
	}
	st := &v.coldStickies[cl.stickyIdx]
	if st.flags&stickyActive == 0 {
		v.freeColdSticky(cl)
		return
	}

	tbl := v.surf.Bindings()
	if tbl == nil {
		return
	}

	// Walk up to nearest enclosing Scroll container, computing node & immediate parent origins inside scroll content space.
	var scrollID NodeID
	nodeX, nodeY := float32(0), float32(0)
	parentX, parentY := float32(0), float32(0)
	for cur := id; cur != 0 && int(cur) < v.nodes.len(); {
		cn := v.nodes.at(int(cur))
		p := cn.parent
		if p == 0 {
			break
		}
		if cur == id {
			nodeX += cn.rect[0]
			nodeY += cn.rect[1]
		} else {
			nodeX += cn.rect[0]
			nodeY += cn.rect[1]
			parentX += cn.rect[0]
			parentY += cn.rect[1]
		}
		if v.nodes.at(int(p)).layoutFlags&layoutFlagScroll != 0 {
			scrollID = p
			break
		}
		cur = p
	}
	if scrollID == 0 || v.nodes.at(int(scrollID)).coldLayout == 0 || v.coldLayouts.at(int(v.nodes.at(int(scrollID)).coldLayout)).scrollIdx == 0 {
		v.cleanupStickyLinks(n.coldLayout)
		return
	}
	cs := &v.coldScrolls[v.coldLayouts.at(int(v.nodes.at(int(scrollID)).coldLayout)).scrollIdx]

	// Determine target LayerBindingID (reuse coldLayer.layerBind if present, otherwise own st.layerBind).
	var targetBind binding.LayerBindingID
	if n.coldLayer != 0 && v.coldLayers.at(int(n.coldLayer)).layerBind != 0 {
		targetBind = v.coldLayers.at(int(n.coldLayer)).layerBind
		if st.layerBind != 0 {
			tbl.FreeLayerBinding(st.layerBind)
			st.layerBind = 0
		}
	} else {
		spec := binding.LayerBindingSpec{
			Target:            n.layer,
			BaseX:             sx,
			BaseY:             sy,
			BaseScaleX:        1,
			BaseScaleY:        1,
			ExplicitBaseScale: true,
			BaseOpacity:       1,
		}
		if n.coldLayer != 0 {
			cly := v.coldLayers.at(int(n.coldLayer))
			spec.BaseScaleX = cly.sx.val
			spec.BaseScaleY = cly.sy.val
			spec.BaseRot = cly.rot.val
			spec.BaseOpacity = cly.opacity
		}
		if st.layerBind == 0 {
			st.layerBind = tbl.AddLayerBinding(spec)
		} else {
			tbl.SetLayerBinding(st.layerBind, spec)
		}
		targetBind = st.layerBind
	}

	parent := n.parent
	if parent == 0 {
		parent = scrollID
	}
	parentW, parentH := v.nodes.at(int(parent)).rect[2], v.nodes.at(int(parent)).rect[3]
	if parent == scrollID {
		if cs.contentW > parentW {
			parentW = cs.contentW
		}
		if cs.contentH > parentH {
			parentH = cs.contentH
		}
	}
	var pInsets Edge
	if v.nodes.at(int(parent)).coldLayout != 0 || v.nodes.at(int(parent)).coldPaint != 0 {
		pInsets = v.nodeContentInsets(parent, v.effectiveDir(parent) == DirRTL)
	}

	// Vertical pinning link (Y axis).
	hasY := false
	var specY binding.LinkSpec
	if st.flags&stickyPinTop != 0 && cs.trackY.IsValid() {
		stickStart := nodeY - st.top
		stickEnd := (parentY + parentH - pInsets.Bottom - n.rect[3]) - st.top
		if stickEnd > stickStart+1e-4 {
			hasY = true
			specY = binding.LinkSpec{
				Motion:      cs.trackY,
				TargetKind:  binding.LinkLayerDY,
				LayerBind:   targetBind,
				InMin:       stickStart,
				InMax:       stickEnd,
				OutMin:      0,
				OutMax:      stickEnd - stickStart,
				Clamp:       true,
				KeepSnapped: true,
			}
		}
	} else if st.flags&stickyPinBottom != 0 && cs.trackY.IsValid() {
		stickEnd := nodeY + n.rect[3] + st.bottom - cs.viewportH
		stickStart := (parentY + pInsets.Top) + n.rect[3] + st.bottom - cs.viewportH
		if stickEnd > stickStart+1e-4 {
			hasY = true
			specY = binding.LinkSpec{
				Motion:      cs.trackY,
				TargetKind:  binding.LinkLayerDY,
				LayerBind:   targetBind,
				InMin:       stickStart,
				InMax:       stickEnd,
				OutMin:      stickStart - stickEnd,
				OutMax:      0,
				Clamp:       true,
				KeepSnapped: true,
			}
		}
	}
	if hasY {
		if st.linkY == 0 {
			st.linkY = tbl.AddLink(specY)
		} else {
			tbl.SetLink(st.linkY, specY)
		}
	} else if st.linkY != 0 {
		tbl.FreeLink(st.linkY)
		st.linkY = 0
	}

	// Horizontal pinning link (X axis).
	hasX := false
	var specX binding.LinkSpec
	if st.flags&stickyPinLeft != 0 && cs.trackX.IsValid() {
		stickStart := nodeX - st.left
		stickEnd := (parentX + parentW - pInsets.Right - n.rect[2]) - st.left
		if stickEnd > stickStart+1e-4 {
			hasX = true
			specX = binding.LinkSpec{
				Motion:      cs.trackX,
				TargetKind:  binding.LinkLayerDX,
				LayerBind:   targetBind,
				InMin:       stickStart,
				InMax:       stickEnd,
				OutMin:      0,
				OutMax:      stickEnd - stickStart,
				Clamp:       true,
				KeepSnapped: true,
			}
		}
	} else if st.flags&stickyPinRight != 0 && cs.trackX.IsValid() {
		stickEnd := nodeX + n.rect[2] + st.right - cs.viewportW
		stickStart := (parentX + pInsets.Left) + n.rect[2] + st.right - cs.viewportW
		if stickEnd > stickStart+1e-4 {
			hasX = true
			specX = binding.LinkSpec{
				Motion:      cs.trackX,
				TargetKind:  binding.LinkLayerDX,
				LayerBind:   targetBind,
				InMin:       stickStart,
				InMax:       stickEnd,
				OutMin:      stickStart - stickEnd,
				OutMax:      0,
				Clamp:       true,
				KeepSnapped: true,
			}
		}
	}
	if hasX {
		if st.linkX == 0 {
			st.linkX = tbl.AddLink(specX)
		} else {
			tbl.SetLink(st.linkX, specX)
		}
	} else if st.linkX != 0 {
		tbl.FreeLink(st.linkX)
		st.linkX = 0
	}
	_ = scene.LayerVisible
}

func (v *View) markDescendantStickiesDirty(scrollID NodeID) {
	if scrollID == 0 || int(scrollID) >= v.nodes.len() || len(v.coldStickies) <= 1 {
		return
	}
	for ch := v.nodes.at(int(scrollID)).firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.markDescendantStickiesDirtyWalk(ch)
	}
}

func (v *View) markDescendantStickiesDirtyWalk(id NodeID) {
	n := v.nodes.at(int(id))
	if !n.isAlive() {
		return
	}
	if n.coldLayout != 0 {
		cl := v.coldLayouts.at(int(n.coldLayout))
		if cl.stickyIdx != 0 && v.coldStickies[cl.stickyIdx].flags&stickyActive != 0 {
			v.markNodeDirty(id, nodeDirtyCommit)
		}
	}
	if n.layoutFlags&layoutFlagScroll != 0 {
		return
	}
	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.markDescendantStickiesDirtyWalk(ch)
	}
}
