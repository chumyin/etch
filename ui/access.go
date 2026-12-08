package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
)

// Access configures accessibility semantics for a UI node.
// Only materialized into rt/engine.AccessSync when Surface.AccessibilityOn() is true.
type Access struct {
	Role            input.AccessRole
	Label           string
	Value           string
	Placeholder     string
	Description     string
	TestID          string
	KeyShortcuts    string
	RoleDescription string
	States          input.AccessStates
	Actions         input.AccessActions
	Min             float64
	Max             float64
	Now             float64
	Step            float64
	SelStart        int
	SelEnd          int
	TextRuns        []input.AccessTextRun
	LineBoxes       []input.AccessLineBox
	Level           int
	PosInSet        int
	SetSize         int
	RowCount        int
	ColCount        int
	RowIndex        int
	ColIndex        int
	RowSpan         int
	ColSpan         int
	Current         input.AccessCurrent
	AutoComplete    input.AccessAutoComplete
	HasPopup        input.AccessPopup
	Controls        []*Ref
	DescribedBy     []*Ref
	ErrorMessage    []*Ref
	OnAction        func(kind input.AccessActionKind, ev input.SurfaceEvent) bool
}

// AccessProvider lazily supplies virtual accessibility children for virtualized
// containers (e.g. a 10,000-row list backed by < 40 live UI nodes) only when AT is active.
//
// In v1.x, AccessProvider's 3-method set stays fixed; optional capabilities
// (such as AccessFocusedProvider) are added via separate opt-in interfaces and
// new fields on input.AccessNode rather than expanding AccessProvider itself.
type AccessProvider interface {
	AccessChildCount() int
	AccessChild(index int) input.AccessNode
	AccessAction(index int, action input.AccessActionKind, ev input.SurfaceEvent) bool
}

// AccessFocusedProvider may optionally be implemented alongside AccessProvider
// to expose a focused virtual child index (exposed as its virtual AccessNode ID).
// Future optional virtual A11y capabilities follow this same companion-interface pattern.
type AccessFocusedProvider interface {
	AccessFocusedChild() (index int, ok bool)
}

type nodeAccess struct {
	node              NodeID
	access            Access
	hasAccess         bool
	provider          AccessProvider
	hasProvider       bool
	extraControls     []*Ref
	extraDescribedBy  []*Ref
	extraErrorMessage []*Ref
	extraTestID       string
	hasExtraInvalid   bool
	extraInvalid      bool
}

func (v *View) allocNodeAccess(id NodeID) *nodeAccess {
	in := v.allocNodeInteract(id)
	if in.accessIdx != 0 {
		na := &v.accessNodes[in.accessIdx]
		na.node = id
		return na
	}
	var idx uint32
	if c := len(v.freeAccesses); c > 0 {
		idx = v.freeAccesses[c-1]
		v.freeAccesses = v.freeAccesses[:c-1]
	} else {
		idx = uint32(len(v.accessNodes))
		v.accessNodes = append(v.accessNodes, nodeAccess{})
	}
	v.accessNodes[idx] = nodeAccess{node: id}
	in.accessIdx = idx
	return &v.accessNodes[idx]
}

func (v *View) nodeAccessIf(id NodeID) *nodeAccess {
	in := v.nodeInteractIf(id)
	if in == nil || in.accessIdx == 0 || int(in.accessIdx) >= len(v.accessNodes) {
		return nil
	}
	return &v.accessNodes[in.accessIdx]
}

func (v *View) freeNodeAccess(in *nodeInteract) {
	if in == nil || in.accessIdx == 0 {
		return
	}
	idx := in.accessIdx
	if int(idx) < len(v.accessNodes) {
		v.accessNodes[idx] = nodeAccess{}
		v.freeAccesses = append(v.freeAccesses, idx)
	}
	in.accessIdx = 0
}

func (v *View) setNodeAccess(id NodeID, a Access) {
	na := v.allocNodeAccess(id)
	if a.TestID == "" && na.extraTestID != "" {
		a.TestID = na.extraTestID
	}
	if na.hasExtraInvalid {
		if na.extraInvalid {
			a.States |= input.AccessInvalid
		} else {
			a.States &^= input.AccessInvalid
		}
	}
	na.access = a
	na.hasAccess = true
}

func (v *View) setNodeTestID(id NodeID, testID string) {
	na := v.allocNodeAccess(id)
	na.extraTestID = testID
	na.access.TestID = testID
}

func (v *View) setNodeInvalid(id NodeID, invalid bool) {
	na := v.allocNodeAccess(id)
	na.hasExtraInvalid = true
	na.extraInvalid = invalid
	if invalid {
		na.access.States |= input.AccessInvalid
	} else {
		na.access.States &^= input.AccessInvalid
	}
}

func appendUniqueRefs(dst, refs []*Ref) []*Ref {
	for _, r := range refs {
		if r == nil {
			continue
		}
		dup := false
		for _, prev := range dst {
			if prev == r {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, r)
		}
	}
	return dst
}

func (v *View) addNodeAccessControls(id NodeID, refs []*Ref) {
	if len(refs) == 0 {
		return
	}
	na := v.allocNodeAccess(id)
	na.extraControls = appendUniqueRefs(na.extraControls, refs)
}

func (v *View) addNodeAccessErrorMessage(id NodeID, refs []*Ref) {
	if len(refs) == 0 {
		return
	}
	na := v.allocNodeAccess(id)
	na.extraErrorMessage = appendUniqueRefs(na.extraErrorMessage, refs)
}

func (v *View) addNodeAccessDescribedBy(id NodeID, refs []*Ref) {
	if len(refs) == 0 {
		return
	}
	na := v.allocNodeAccess(id)
	na.extraDescribedBy = appendUniqueRefs(na.extraDescribedBy, refs)
}

func (v *View) setNodeAccessProvider(id NodeID, p AccessProvider) {
	na := v.allocNodeAccess(id)
	na.provider = p
	na.hasProvider = p != nil
}

// VirtualAccessID returns the deterministic accessibility ID assigned to virtual
// child index hosted by NodeID hostID.
func virtualAccessID(hostID NodeID, index int) uint64 {
	return (uint64(hostID) << 32) | uint64(uint32(index)+1)
}

func decodeVirtualAccessID(id uint64) (hostID NodeID, index int, ok bool) {
	if id>>32 == 0 || uint32(id) == 0 {
		return 0, 0, false
	}
	return NodeID(id >> 32), int(uint32(id) - 1), true
}

// Announce queues a polite assistive-technology announcement when AccessibilityOn() is true.
func (c *Ctx) Announce(msg string) {
	if c != nil && c.v != nil {
		c.v.Announce(msg)
	}
}

// Announce queues a polite assistive-technology announcement when AccessibilityOn() is true.
func (v *View) Announce(msg string) {
	if v == nil || v.detached.Load() || v.surf == nil || !v.surf.AccessibilityOn() || msg == "" {
		return
	}
	v.ensureAccessSync().Announce(msg)
	v.surf.MarkDirty(input.DirtyAccess)
}

// Alert queues an assertive assistive-technology alert when AccessibilityOn() is true.
func (c *Ctx) Alert(msg string) {
	if c != nil && c.v != nil {
		c.v.Alert(msg)
	}
}

// Alert queues an assertive assistive-technology alert when AccessibilityOn() is true.
func (v *View) Alert(msg string) {
	if v == nil || v.detached.Load() || v.surf == nil || !v.surf.AccessibilityOn() || msg == "" {
		return
	}
	v.ensureAccessSync().Alert(msg)
	v.surf.MarkDirty(input.DirtyAccess)
}

func (v *View) ensureAccessSync() *engine.AccessSync {
	if v.accessSync == nil {
		v.accessSync = engine.NewAccessSync()
	}
	if v.accessLiveGen == nil {
		v.accessLiveGen = make(map[uint64]uint32, 32)
	}
	return v.accessSync
}

func (v *View) resolveAccessRefs(refs []*Ref, dst []uint64) []uint64 {
	return v.resolveMergedAccessRefs(refs, nil, dst)
}

func (v *View) resolveMergedAccessRefs(refs, extra []*Ref, dst []uint64) []uint64 {
	if len(refs) == 0 && len(extra) == 0 {
		return nil
	}
	out := dst[:0]
	appendResolved := func(src []*Ref) {
		for _, r := range src {
			if r == nil || r.v.Load() != v {
				continue
			}
			nid := r.nodeID()
			if nid == 0 || !v.isNodeVisibleInTree(nid) {
				continue
			}
			uid := uint64(nid)
			dup := false
			for _, prev := range out {
				if prev == uid {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, uid)
			}
		}
	}
	appendResolved(refs)
	appendResolved(extra)
	return out
}

func (v *View) onAccess(s *engine.Surface) {
	if v == nil || v.detached.Load() || s == nil || !s.AccessibilityOn() {
		return
	}
	syncer := v.ensureAccessSync()
	v.accessWalkGen++
	if v.accessWalkGen == 0 {
		v.accessWalkGen = 1
	}
	gen := v.accessWalkGen

	if len(v.accessOrderBuf) == 0 {
		v.accessOrderBuf = make([][]uint64, 1, 8)
	}
	v.accessOrderBuf[0] = v.accessOrderBuf[0][:0]

	if topModal := v.topModalPortal(); topModal != nil {
		mw, mh := v.nodeWorldOrigin(topModal.id)
		ox := mw - v.nodes.at(int(topModal.id)).rect[0]
		oy := mh - v.nodes.at(int(topModal.id)).rect[1]
		v.appendAccessSubtree(topModal.id, 0, 0, gen, ox, oy, 1, 1, false)
		for i := range v.portalStack {
			pe := v.portalStack[i]
			if pe.id != topModal.id && pe.opts.ModalExempt && v.isNodeVisibleInTree(pe.id) && !v.isNodeInExitingPresence(pe.id) {
				px, py := v.nodeWorldOrigin(pe.id)
				v.appendAccessSubtree(pe.id, 0, 0, gen, px-v.nodes.at(int(pe.id)).rect[0], py-v.nodes.at(int(pe.id)).rect[1], 1, 1, false)
			}
		}
	} else if v.rootNode != 0 && int(v.rootNode) < v.nodes.len() && v.nodes.at(int(v.rootNode)).isAlive() {
		v.appendAccessSubtree(v.rootNode, 0, 0, gen, 0, 0, 1, 1, false)
	}
	syncer.SetChildOrder(0, v.accessOrderBuf[0])

	for id, seenGen := range v.accessLiveGen {
		if seenGen != gen {
			syncer.Remove(id)
			delete(v.accessLiveGen, id)
		}
	}

	focusAX := uint64(0)
	for cur := v.focusedNode; cur != 0 && int(cur) < v.nodes.len() && v.nodes.at(int(cur)).isAlive(); cur = v.nodes.at(int(cur)).parent {
		if v.accessLiveGen[uint64(cur)] == gen {
			focusAX = uint64(cur)
			if na := v.nodeAccessIf(cur); na != nil && na.hasProvider && na.provider != nil {
				if fp, ok := na.provider.(AccessFocusedProvider); ok {
					if vidx, okF := fp.AccessFocusedChild(); okF && vidx >= 0 {
						vid := virtualAccessID(cur, vidx)
						if v.accessLiveGen[vid] == gen {
							focusAX = vid
						}
					}
				}
			}
			break
		}
	}
	syncer.SetFocus(focusAX)
	syncer.Flush(s)
}

func (v *View) appendAccessSubtree(id NodeID, parentAXID uint64, depth int, gen uint32, ox, oy, accSX, accSY float32, inScroll bool) {
	n := v.nodes.at(int(id))
	if !n.isAlive() || n.isCollapsed() || n.isHidden() || v.isNodeInExitingPresence(id) {
		return
	}
	in := v.nodeInteractIf(id)
	var na *nodeAccess
	if in != nil && in.accessIdx != 0 && int(in.accessIdx) < len(v.accessNodes) {
		na = &v.accessNodes[in.accessIdx]
	}

	var textLabel string
	hasText := false
	if n.coldText != 0 && int(n.coldText) < v.coldTexts.len() {
		ct := v.coldTexts.at(int(n.coldText))
		textLabel = ct.str
		if ex := v.coldTextExtraOf(ct); ex != nil && ex.st != nil {
			textLabel = ex.st.Peek()
		}
		hasText = textLabel != ""
	}

	hasExplicit := na != nil && na.hasAccess
	hasProvider := na != nil && na.hasProvider && na.provider != nil
	hasFocusConfig := in != nil && (in.focusable || (in.hasFocus && in.focus.Disabled))
	hasClick := in != nil && (in.onClick != nil || in.input.OnClick != nil)
	hasTextInput := in != nil && in.hasTextInput
	hasTestID := na != nil && na.access.TestID != ""
	hasExtraRel := na != nil && (len(na.extraControls) > 0 || len(na.extraDescribedBy) > 0 || len(na.extraErrorMessage) > 0 || na.hasExtraInvalid)
	emit := hasExplicit || hasProvider || hasFocusConfig || hasClick || hasTextInput || hasText || hasTestID || hasExtraRel

	var tx, ty float32
	lsx, lsy := float32(1), float32(1)
	var origX, origY float32
	if n.coldLayer != 0 {
		tx, ty = v.nodeLayerTranslation(n)
		lsx, lsy, origX, origY = v.nodeLayerScaleAndOrigin(n)
	}
	var wx, wy float32
	var combSX, combSY float32
	if in != nil && in.hasPortal {
		px, py := v.nodeWorldOrigin(id)
		wx = px + tx + origX*(1-lsx)
		wy = py + ty + origY*(1-lsy)
		combSX, combSY = lsx, lsy
	} else {
		wx = ox + accSX*(n.rect[0]+tx+origX*(1-lsx))
		wy = oy + accSY*(n.rect[1]+ty+origY*(1-lsy))
		combSX = accSX * lsx
		combSY = accSY * lsy
	}
	sx, sy := float32(0), float32(0)
	isScroll := n.layoutFlags&layoutFlagScroll != 0
	if isScroll {
		sx, sy = v.nodeScrollOffset(id)
	}
	childOX, childOY := wx-sx*combSX, wy-sy*combSY
	childInScroll := inScroll || isScroll

	if emit {
		var an input.AccessNode
		if hasExplicit {
			a := &na.access
			an = input.AccessNode{
				Role:            a.Role,
				Label:           a.Label,
				Value:           a.Value,
				Placeholder:     a.Placeholder,
				Description:     a.Description,
				TestID:          a.TestID,
				KeyShortcuts:    a.KeyShortcuts,
				RoleDescription: a.RoleDescription,
				States:          a.States,
				Actions:         a.Actions,
				Min:             a.Min,
				Max:             a.Max,
				Now:             a.Now,
				Step:            a.Step,
				SelStart:        a.SelStart,
				SelEnd:          a.SelEnd,
				TextRuns:        a.TextRuns,
				LineBoxes:       a.LineBoxes,
				Level:           a.Level,
				PosInSet:        a.PosInSet,
				SetSize:         a.SetSize,
				RowCount:        a.RowCount,
				ColCount:        a.ColCount,
				RowIndex:        a.RowIndex,
				ColIndex:        a.ColIndex,
				RowSpan:         a.RowSpan,
				ColSpan:         a.ColSpan,
				Current:         a.Current,
				AutoComplete:    a.AutoComplete,
				HasPopup:        a.HasPopup,
			}
			v.accessControlsBuf = v.resolveMergedAccessRefs(a.Controls, na.extraControls, v.accessControlsBuf)
			v.accessDescribedBuf = v.resolveMergedAccessRefs(a.DescribedBy, na.extraDescribedBy, v.accessDescribedBuf)
			v.accessErrMsgBuf = v.resolveMergedAccessRefs(a.ErrorMessage, na.extraErrorMessage, v.accessErrMsgBuf)
			an.Controls = v.accessControlsBuf
			an.DescribedBy = v.accessDescribedBuf
			an.ErrorMessage = v.accessErrMsgBuf
		} else if na != nil {
			if len(na.extraControls) > 0 {
				v.accessControlsBuf = v.resolveAccessRefs(na.extraControls, v.accessControlsBuf)
				an.Controls = v.accessControlsBuf
			}
			if len(na.extraDescribedBy) > 0 {
				v.accessDescribedBuf = v.resolveAccessRefs(na.extraDescribedBy, v.accessDescribedBuf)
				an.DescribedBy = v.accessDescribedBuf
			}
			if len(na.extraErrorMessage) > 0 {
				v.accessErrMsgBuf = v.resolveAccessRefs(na.extraErrorMessage, v.accessErrMsgBuf)
				an.ErrorMessage = v.accessErrMsgBuf
			}
			if na.hasExtraInvalid && na.extraInvalid {
				an.States |= input.AccessInvalid
			}
		}
		if an.TestID == "" && na != nil {
			an.TestID = na.access.TestID
		}
		if hasText && !hasExplicit {
			an.Role = input.RoleText
			an.Label = textLabel
		} else if hasText && an.Label == "" {
			an.Label = textLabel
		}
		if in != nil {
			if hasFocusConfig {
				if in.focus.Disabled {
					an.States |= input.AccessDisabled
				} else if in.focusable {
					an.States |= input.AccessFocusable
					an.Actions |= input.ActionFocus
				}
			}
			if hasTextInput && !hasExplicit && an.Role == input.RoleGroup {
				an.Role = input.RoleTextField
			}
			if in.onClick != nil || in.input.OnClick != nil {
				an.Actions |= input.ActionPress
				if !hasExplicit && an.Role == input.RoleGroup {
					an.Role = input.RoleButton
				}
			}
		}
		if inScroll && (an.Actions != 0 || an.States&input.AccessFocusable != 0) {
			an.Actions |= input.ActionScrollIntoView
		}
		an.ID = uint64(id)
		an.ParentID = parentAXID
		an.Bounds = geom.RectF{
			X: float64(wx),
			Y: float64(wy),
			W: float64(n.rect[2] * combSX),
			H: float64(n.rect[3] * combSY),
		}
		v.accessSync.Upsert(an)
		v.accessLiveGen[an.ID] = gen
		v.accessOrderBuf[depth] = append(v.accessOrderBuf[depth], an.ID)

		nextDepth := depth + 1
		if nextDepth >= len(v.accessOrderBuf) {
			v.accessOrderBuf = append(v.accessOrderBuf, nil)
		}
		v.accessOrderBuf[nextDepth] = v.accessOrderBuf[nextDepth][:0]

		if hasProvider {
			cnt := na.provider.AccessChildCount()
			for i := 0; i < cnt; i++ {
				cn := na.provider.AccessChild(i)
				cn.ID = virtualAccessID(id, i)
				cn.ParentID = uint64(id)
				cn.Bounds.X = float64(childOX) + cn.Bounds.X*float64(combSX)
				cn.Bounds.Y = float64(childOY) + cn.Bounds.Y*float64(combSY)
				cn.Bounds.W *= float64(combSX)
				cn.Bounds.H *= float64(combSY)
				if childInScroll && (cn.Actions != 0 || cn.States&input.AccessFocusable != 0) {
					cn.Actions |= input.ActionScrollIntoView
				}
				v.accessSync.Upsert(cn)
				v.accessLiveGen[cn.ID] = gen
				v.accessOrderBuf[nextDepth] = append(v.accessOrderBuf[nextDepth], cn.ID)
			}
		}

		for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
			v.appendAccessSubtree(ch, uint64(id), nextDepth, gen, childOX, childOY, combSX, combSY, childInScroll)
		}
		v.accessSync.SetChildOrder(uint64(id), v.accessOrderBuf[nextDepth])
		return
	}

	for ch := n.firstChild; ch != 0; ch = v.nodes.at(int(ch)).nextSibling {
		v.appendAccessSubtree(ch, parentAXID, depth, gen, childOX, childOY, combSX, combSY, childInScroll)
	}
}

func (v *View) nodeLayerTranslation(n *hotNode) (tx, ty float32) {
	if n == nil || n.coldLayer == 0 {
		return 0, 0
	}
	cl := v.coldLayers.at(int(n.coldLayer))
	if cl.tx.handle == 0 {
		tx = cl.tx.val
	}
	if cl.ty.handle == 0 {
		ty = cl.ty.val
	}
	if cl.layerBind != 0 && v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			dx, dy := tbl.LayerDynamicTranslation(cl.layerBind, v.surf.Motion())
			if cl.tx.handle != 0 {
				tx = dx
			} else {
				tx += dx
			}
			if cl.ty.handle != 0 {
				ty = dy
			} else {
				ty += dy
			}
			return tx, ty
		}
	}
	if cl.tx.handle != 0 {
		tx = cl.tx.val
	}
	if cl.ty.handle != 0 {
		ty = cl.ty.val
	}
	return tx, ty
}

func (v *View) nodeLayerScaleAndOrigin(n *hotNode) (sx, sy, ox, oy float32) {
	sx, sy = 1, 1
	if n == nil || n.coldLayer == 0 {
		return sx, sy, 0, 0
	}
	cl := v.coldLayers.at(int(n.coldLayer))
	ox = cl.originX * n.rect[2]
	oy = cl.originY * n.rect[3]
	if cl.sx.handle == 0 {
		sx = cl.sx.val
	}
	if cl.sy.handle == 0 {
		sy = cl.sy.val
	}
	if cl.layerBind != 0 && v.surf != nil {
		if tbl := v.surf.Bindings(); tbl != nil {
			dsx, dsy := tbl.LayerDynamicScale(cl.layerBind, v.surf.Motion())
			sx *= dsx
			sy *= dsy
			return sx, sy, ox, oy
		}
	}
	if cl.sx.handle != 0 {
		sx = cl.sx.val
	}
	if cl.sy.handle != 0 {
		sy = cl.sy.val
	}
	return sx, sy, ox, oy
}

func (v *View) handleAccessAction(ev input.SurfaceEvent) bool {
	topModal := v.topModalPortal()
	if hostID, idx, isVirt := decodeVirtualAccessID(ev.ID); isVirt {
		if int(hostID) >= v.nodes.len() || !v.nodes.at(int(hostID)).isAlive() || !v.isNodeVisibleInTree(hostID) {
			return false
		}
		if topModal != nil && !v.isDescendantOrEqual(hostID, topModal.id) {
			return false
		}
		na := v.nodeAccessIf(hostID)
		if na == nil || !na.hasProvider || na.provider == nil {
			return false
		}
		if idx < 0 || idx >= na.provider.AccessChildCount() {
			return false
		}
		return na.provider.AccessAction(idx, ev.Action, ev)
	}

	id := NodeID(ev.ID)
	if id == 0 || int(id) >= v.nodes.len() || !v.nodes.at(int(id)).isAlive() || !v.isNodeVisibleInTree(id) {
		return false
	}
	if topModal != nil && !v.isDescendantOrEqual(id, topModal.id) {
		return false
	}
	if na := v.nodeAccessIf(id); na != nil && na.hasAccess && na.access.OnAction != nil {
		if na.access.OnAction(ev.Action, ev) {
			return true
		}
	}
	in := v.nodeInteractIf(id)
	disabled := (in != nil && in.hasFocus && in.focus.Disabled)
	switch ev.Action {
	case input.AccessFocus:
		return v.setFocusedNode(id, FocusOpts{Quiet: false, PreventScroll: false}, true)
	case input.AccessScrollIntoView:
		v.execScrollIntoViewID(id, ScrollIntoOpts{Margin: PadAll(8)})
		return true
	case input.AccessPress:
		if disabled {
			return false
		}
		invoked := false
		handled, _ := v.dispatchInputPath(id, ev, func(in *nodeInteract, ie *InputEvent) {
			if in.onClick != nil {
				invoked = true
				in.onClick(ie)
			}
			if !ie.stopProp && in.input.OnClick != nil {
				invoked = true
				in.input.OnClick(ie)
			}
		})
		return handled || invoked
	}
	return false
}
