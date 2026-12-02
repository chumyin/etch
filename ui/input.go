package ui

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/motion"
)

// EventPhase identifies the propagation phase of an InputEvent.
type EventPhase uint8

const (
	PhaseCapture EventPhase = iota + 1
	PhaseTarget
	PhaseBubble
)

// HoverSource distinguishes cursor movement from scroll/layout displacement.
type HoverSource uint8

const (
	HoverPointer HoverSource = iota
	HoverLayout
)

// InputEvent delivers normalized pointer, wheel, hover, key, and text events
// during Capture -> Target -> Bubble propagation. The pointer passed to handlers
// is stack-allocated and valid only for the duration of the callback.
type InputEvent struct {
	Phase       EventPhase
	Target      NodeKey
	Current     NodeKey
	Kind        geom.SurfaceEventKind
	LocalX      float32
	LocalY      float32
	WindowX     float32
	WindowY     float32
	DX          float32
	DY          float32
	Button      int
	Buttons     uint8
	Clicks      int
	Pointer     geom.PointerKind
	Key         geom.Key
	PhysicalKey geom.Key
	Code        geom.KeyCode
	Mods        geom.Modifiers
	Repeat      bool
	Text        string
	ScrollPhase geom.ScrollPhase
	Precise     bool
	Momentum    bool
	Timestamp   time.Duration
	HoverSource HoverSource

	v         *View
	targetID  NodeID
	currentID NodeID
	stopProp  bool
	prevent   bool
	handled   bool
}

// StopPropagation halts further Capture/Bubble propagation while marking the event handled.
func (e *InputEvent) StopPropagation() {
	if e != nil {
		e.stopProp = true
		e.handled = true
	}
}

// PreventDefault suppresses built-in default behavior (e.g. L1 fallback scroll or text insertion)
// and marks the event handled.
func (e *InputEvent) PreventDefault() {
	if e != nil {
		e.prevent = true
		e.handled = true
	}
}

// Handled reports whether any listener stopped propagation or prevented default.
func (e *InputEvent) Handled() bool {
	return e != nil && e.handled
}

// SetCapture directs subsequent pointer moves and releases to the Current node
// until ReleaseCapture or PointerUp/PointerCancel.
func (e *InputEvent) SetCapture() {
	if e == nil || e.v == nil || e.v.surf == nil || e.currentID == 0 {
		return
	}
	e.v.capturedNode = e.currentID
	if r := e.v.surf.Router(); r != nil {
		r.SetCapture(uint64(e.currentID))
	}
}

// ReleaseCapture releases pointer capture on the backing Router.
func (e *InputEvent) ReleaseCapture() {
	if e == nil || e.v == nil || e.v.surf == nil {
		return
	}
	e.v.capturedNode = 0
	if r := e.v.surf.Router(); r != nil {
		r.ReleaseCapture()
	}
}

// Input configures pointer, hover, wheel, keyboard, text, and hit-test behavior on a node.
type Input struct {
	OnCapture       func(*InputEvent)
	OnPointerDown   func(*InputEvent)
	OnPointerMove   func(*InputEvent)
	OnPointerUp     func(*InputEvent)
	OnPointerCancel func(*InputEvent)
	OnClick         func(*InputEvent)
	OnPointerHover  func(entered bool, ev *InputEvent)
	OnLayoutHover   func(entered bool, ev *InputEvent)
	OnScroll        func(*InputEvent)
	OnKeyDown       func(*InputEvent)
	OnKeyUp         func(*InputEvent)
	OnTextInput     func(*InputEvent)
	HitSlop         Edge
	Opaque          bool
	PassThrough     bool
	PreserveFocus   bool
	CustomHit       func(localX, localY float32) bool
}

type nodeInteract struct {
	node             NodeID
	input            Input
	focus            FocusNode
	dragSourceIdx    uint32
	dropTargetIdx    uint32
	portalIdx        uint32
	textInputIdx     uint32
	textInputGen     uint32
	accessIdx        uint32
	onHover          func(bool)
	onClick          func(*InputEvent)
	onKeyDown        func(*InputEvent)
	cursor           geom.Cursor
	hasCursor        bool
	hasInput         bool
	hasHoverFn       bool
	hasLayoutHover   bool
	hasHitSlop       bool
	hitSlop          Edge
	opaque           bool
	passThrough      bool
	preserveFocus    bool
	focusable        bool
	hasFocus         bool
	focusTrap        bool
	captureShortcuts bool
	hasDragSource    bool
	hasDropTarget    bool
	hasPortal        bool
	hasTextInput     bool
}

func (v *View) allocDragSourceSlot(in *nodeInteract, ds DragSource) {
	idx := in.dragSourceIdx
	if idx == 0 {
		if c := len(v.freeDragSources); c > 0 {
			idx = v.freeDragSources[c-1]
			v.freeDragSources = v.freeDragSources[:c-1]
		} else {
			idx = uint32(len(v.dragSources))
			v.dragSources = append(v.dragSources, DragSource{})
		}
		in.dragSourceIdx = idx
	}
	v.dragSources[idx] = ds
}

func (v *View) allocDropTargetSlot(in *nodeInteract, dt DropTarget) {
	idx := in.dropTargetIdx
	if idx == 0 {
		if c := len(v.freeDropTargets); c > 0 {
			idx = v.freeDropTargets[c-1]
			v.freeDropTargets = v.freeDropTargets[:c-1]
		} else {
			idx = uint32(len(v.dropTargets))
			v.dropTargets = append(v.dropTargets, DropTarget{})
		}
		in.dropTargetIdx = idx
	}
	v.dropTargets[idx] = dt
}

func (v *View) allocPortalSlot(in *nodeInteract, opts PortalOpts) {
	idx := in.portalIdx
	if idx == 0 {
		if c := len(v.freePortalConfigs); c > 0 {
			idx = v.freePortalConfigs[c-1]
			v.freePortalConfigs = v.freePortalConfigs[:c-1]
		} else {
			idx = uint32(len(v.portalConfigs))
			v.portalConfigs = append(v.portalConfigs, PortalOpts{})
		}
		in.portalIdx = idx
	}
	v.portalConfigs[idx] = opts
}

func (v *View) allocTextInputSlot(in *nodeInteract, opts TextInputOpts) {
	idx := in.textInputIdx
	if idx == 0 {
		if c := len(v.freeTextInputs); c > 0 {
			idx = v.freeTextInputs[c-1]
			v.freeTextInputs = v.freeTextInputs[:c-1]
		} else {
			idx = uint32(len(v.textInputs))
			v.textInputs = append(v.textInputs, TextInputOpts{})
		}
		in.textInputIdx = idx
	}
	v.textInputs[idx] = opts
}

func (in *nodeInteract) dragSourceAt(v *View) *DragSource {
	if in == nil || in.dragSourceIdx == 0 || int(in.dragSourceIdx) >= len(v.dragSources) {
		return nil
	}
	return &v.dragSources[in.dragSourceIdx]
}

func (in *nodeInteract) dropTargetAt(v *View) *DropTarget {
	if in == nil || in.dropTargetIdx == 0 || int(in.dropTargetIdx) >= len(v.dropTargets) {
		return nil
	}
	return &v.dropTargets[in.dropTargetIdx]
}

func (in *nodeInteract) portalAt(v *View) *PortalOpts {
	if in == nil || in.portalIdx == 0 || int(in.portalIdx) >= len(v.portalConfigs) {
		return nil
	}
	return &v.portalConfigs[in.portalIdx]
}

func (in *nodeInteract) textInputAt(v *View) *TextInputOpts {
	if in == nil || in.textInputIdx == 0 || int(in.textInputIdx) >= len(v.textInputs) {
		return nil
	}
	return &v.textInputs[in.textInputIdx]
}

func (v *View) releaseInteractRareSlabs(in *nodeInteract) {
	if in.dragSourceIdx != 0 {
		if int(in.dragSourceIdx) < len(v.dragSources) {
			v.dragSources[in.dragSourceIdx] = DragSource{}
			v.freeDragSources = append(v.freeDragSources, in.dragSourceIdx)
		}
		in.dragSourceIdx = 0
	}
	if in.dropTargetIdx != 0 {
		if int(in.dropTargetIdx) < len(v.dropTargets) {
			v.dropTargets[in.dropTargetIdx] = DropTarget{}
			v.freeDropTargets = append(v.freeDropTargets, in.dropTargetIdx)
		}
		in.dropTargetIdx = 0
	}
	if in.portalIdx != 0 {
		if int(in.portalIdx) < len(v.portalConfigs) {
			v.portalConfigs[in.portalIdx] = PortalOpts{}
			v.freePortalConfigs = append(v.freePortalConfigs, in.portalIdx)
		}
		in.portalIdx = 0
	}
	if in.textInputIdx != 0 {
		if int(in.textInputIdx) < len(v.textInputs) {
			v.textInputs[in.textInputIdx] = TextInputOpts{}
			v.freeTextInputs = append(v.freeTextInputs, in.textInputIdx)
		}
		in.textInputIdx = 0
	}
}

func (v *View) allocNodeInteract(id NodeID) *nodeInteract {
	n := &v.nodes[id]
	cl := v.allocColdLayout(n)
	hk := v.allocNodeHook(id, cl)
	if hk.interactIdx != 0 {
		in := &v.interacts[hk.interactIdx]
		in.node = id
		return in
	}
	var idx uint32
	if c := len(v.freeInteracts); c > 0 {
		idx = v.freeInteracts[c-1]
		v.freeInteracts = v.freeInteracts[:c-1]
	} else {
		idx = uint32(len(v.interacts))
		v.interacts = append(v.interacts, nodeInteract{})
	}
	v.interacts[idx] = nodeInteract{node: id}
	hk.interactIdx = idx
	return &v.interacts[idx]
}

func (v *View) nodeInteractIf(id NodeID) *nodeInteract {
	if id == 0 || int(id) >= len(v.nodes) {
		return nil
	}
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return nil
	}
	hkIdx := v.coldLayouts[n.coldLayout].hookIdx
	if hkIdx == 0 {
		return nil
	}
	iIdx := v.nodeHooks[hkIdx].interactIdx
	if iIdx == 0 {
		return nil
	}
	return &v.interacts[iIdx]
}

func removeNodeIDFromSlice(dst *[]NodeID, id NodeID) {
	s := *dst
	for i, x := range s {
		if x == id {
			last := len(s) - 1
			s[i] = s[last]
			*dst = s[:last]
			return
		}
	}
}

func (v *View) removeLayoutHoverNode(id NodeID) {
	removeNodeIDFromSlice(&v.layoutHoverNodes, id)
}

func (v *View) resetNodeInteractOnReuse(hk *nodeHook) {
	if hk.interactIdx == 0 {
		return
	}
	in := &v.interacts[hk.interactIdx]
	v.freeNodeAccess(in)
	v.releaseInteractRareSlabs(in)
	if in.hasDropTarget {
		removeNodeIDFromSlice(&v.dropTargetNodes, hk.node)
		v.dropFormatsDirty = true
	}
	if in.hasLayoutHover {
		v.removeLayoutHoverNode(hk.node)
		if v.layoutHoverCount > 0 {
			v.layoutHoverCount--
		}
	}
	if in.captureShortcuts {
		removeNodeIDFromSlice(&v.shortcutCaptureNodes, hk.node)
	}
	*in = nodeInteract{node: hk.node}
}

func (v *View) freeNodeInteract(hk *nodeHook) {
	if hk.interactIdx == 0 {
		return
	}
	idx := hk.interactIdx
	in := &v.interacts[idx]
	v.onNodeFreedFocus(hk.node, in.focusTrap)
	v.onNodeRemovedDrag(hk.node)
	v.removeFromHoverChains(hk.node, false)
	v.freeNodeAccess(in)
	v.releaseInteractRareSlabs(in)
	if in.hasPortal {
		v.removePortalEntry(hk.node)
	}
	if hk.node == v.imeNode {
		v.syncTextInput()
	}
	if in.hasDropTarget {
		removeNodeIDFromSlice(&v.dropTargetNodes, hk.node)
		v.dropFormatsDirty = true
	}
	if in.hasLayoutHover {
		v.removeLayoutHoverNode(hk.node)
		if v.layoutHoverCount > 0 {
			v.layoutHoverCount--
		}
	}
	if in.captureShortcuts {
		removeNodeIDFromSlice(&v.shortcutCaptureNodes, hk.node)
	}
	*in = nodeInteract{}
	v.freeInteracts = append(v.freeInteracts, idx)
	hk.interactIdx = 0
}

func (in *nodeInteract) syncDerivedFlags(v *View) {
	wantLayoutHover := in.input.OnLayoutHover != nil
	if wantLayoutHover != in.hasLayoutHover {
		if wantLayoutHover {
			v.layoutHoverCount++
			v.layoutHoverNodes = append(v.layoutHoverNodes, in.node)
		} else {
			v.removeLayoutHoverNode(in.node)
			if v.layoutHoverCount > 0 {
				v.layoutHoverCount--
			}
		}
		in.hasLayoutHover = wantLayoutHover
	}
}

func (in *nodeInteract) wantsPointerHandler() bool {
	if in.onHover != nil || in.onClick != nil || (in.focusable && !in.focus.Disabled) || in.hasDragSource || in.hasPortal {
		return true
	}
	inp := &in.input
	return inp.OnCapture != nil || inp.OnPointerDown != nil || inp.OnPointerMove != nil ||
		inp.OnPointerUp != nil || inp.OnPointerCancel != nil || inp.OnClick != nil ||
		inp.OnPointerHover != nil || inp.OnLayoutHover != nil || inp.OnScroll != nil
}

func (in *nodeInteract) wantsHitRegion() bool {
	return in.wantsPointerHandler() || in.hasCursor || in.hasHitSlop || in.opaque ||
		in.passThrough || in.preserveFocus || in.focusable || in.hasDropTarget ||
		in.input.CustomHit != nil ||
		in.input.OnLayoutHover != nil || in.input.OnKeyDown != nil || in.onKeyDown != nil ||
		in.input.OnKeyUp != nil || in.input.OnTextInput != nil
}

func (v *View) setNodeInput(id NodeID, inp Input) {
	in := v.allocNodeInteract(id)
	in.input = inp
	in.hasInput = true
	if inp.HitSlop != (Edge{}) {
		in.hitSlop = inp.HitSlop
		in.hasHitSlop = true
	}
	in.opaque = in.opaque || inp.Opaque
	in.passThrough = in.passThrough || inp.PassThrough
	in.preserveFocus = in.preserveFocus || inp.PreserveFocus
	in.syncDerivedFlags(v)
}

func (v *View) setNodeCursor(id NodeID, cur geom.Cursor) {
	in := v.allocNodeInteract(id)
	in.cursor = cur
	in.hasCursor = true
}

func (v *View) setNodeOnClick(id NodeID, fn func(*InputEvent)) {
	in := v.allocNodeInteract(id)
	in.onClick = fn
	if fn != nil {
		in.opaque = true
	}
}

func (v *View) setNodeOnHover(id NodeID, fn func(bool)) {
	in := v.allocNodeInteract(id)
	in.onHover = fn
	in.hasHoverFn = fn != nil
}

func (v *View) setNodeOnKeyDown(id NodeID, fn func(*InputEvent)) {
	in := v.allocNodeInteract(id)
	in.onKeyDown = fn
}

func (v *View) setNodeHitSlop(id NodeID, e Edge) {
	in := v.allocNodeInteract(id)
	in.hitSlop = e
	in.hasHitSlop = e != (Edge{})
}

func (v *View) setNodeOpaque(id NodeID, opaque bool) {
	v.allocNodeInteract(id).opaque = opaque
}

func (v *View) setNodePassThrough(id NodeID, pass bool) {
	v.allocNodeInteract(id).passThrough = pass
}

func (v *View) setNodePreserveFocus(id NodeID, preserve bool) {
	v.allocNodeInteract(id).preserveFocus = preserve
}

func (v *View) hasHitSubtree(id NodeID) bool {
	w := int(id >> 6)
	return w < len(v.hitSubtreeBits) && (v.hitSubtreeBits[w]&(uint64(1)<<(id&63))) != 0
}

func (v *View) markHitSubtree(id NodeID) {
	if id == 0 {
		return
	}
	if need := int(len(v.nodes)>>6) + 1; len(v.hitSubtreeBits) < need {
		grown := make([]uint64, need)
		copy(grown, v.hitSubtreeBits)
		v.hitSubtreeBits = grown
	}
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		w := int(cur >> 6)
		mask := uint64(1) << (cur & 63)
		if v.hitSubtreeBits[w]&mask != 0 {
			break
		}
		v.hitSubtreeBits[w] |= mask
	}
}

func (v *View) clearHitSubtreeBit(id NodeID) {
	w := int(id >> 6)
	if w < len(v.hitSubtreeBits) {
		v.hitSubtreeBits[w] &^= uint64(1) << (id & 63)
	}
}

func (v *View) hasFollowingHitSibling(id NodeID) bool {
	for ch := v.nodes[id].firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		if v.hasHitSubtree(ch) {
			return true
		}
	}
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		for sib, steps := v.nodes[cur].nextSibling, 0; sib != 0; sib = v.nodes[sib].nextSibling {
			if v.hasHitSubtree(sib) {
				return true
			}
			steps++
			if steps >= 16 {
				return true
			}
		}
	}
	return false
}

func (v *View) removeNodeHitRegion(id NodeID) {
	if id == 0 || v.surf == nil {
		return
	}
	if v.capturedNode == id {
		v.capturedNode = 0
	}
	if idx := v.surf.Hit(); idx != nil {
		idx.Remove(uint64(id))
	}
	if r := v.surf.Router(); r != nil {
		r.InvalidateNode(uint64(id), v.surf.Bindings(), v.surf.Motion())
	}
	if int(id) < len(v.nodes) && v.nodes[id].coldLayout != 0 {
		cl := &v.coldLayouts[v.nodes[id].coldLayout]
		if cl.scrollIdx != 0 {
			v.coldScrolls[cl.scrollIdx].hitSynced = false
		}
		if cl.hookIdx != 0 {
			v.nodeHooks[cl.hookIdx].hasHitRegion = false
		}
	}
}

func (v *View) syncNodeHitRegion(id NodeID, layer scene.LayerID, lx, ly, w, h float32, regZ int32) {
	if v.surf == nil {
		return
	}
	n := &v.nodes[id]
	if n.coldLayout == 0 {
		return
	}
	cl := &v.coldLayouts[n.coldLayout]
	if cl.hookIdx == 0 && cl.scrollIdx == 0 {
		return
	}

	var in *nodeInteract
	var hk *nodeHook
	if cl.hookIdx != 0 {
		hk = &v.nodeHooks[cl.hookIdx]
		if hk.interactIdx != 0 {
			in = &v.interacts[hk.interactIdx]
		}
	}

	hasScroll := cl.scrollIdx != 0
	wantsHit := !v.isNodeInExitingPresence(id) && (hasScroll || (in != nil && in.wantsHitRegion()))
	if !wantsHit {
		if (hk != nil && hk.hasHitRegion) || (hasScroll && v.coldScrolls[cl.scrollIdx].hitSynced) {
			v.removeNodeHitRegion(id)
		}
		return
	}

	var flags hit.NodeFlags
	var slop [4]float32
	var cursor geom.Cursor
	var customHit func(float32, float32) bool
	hasHandler := false

	if in != nil {
		if in.wantsPointerHandler() {
			hasHandler = true
		}
		if in.onHover != nil || in.input.OnPointerHover != nil || in.hasCursor || in.input.OnLayoutHover != nil {
			flags |= hit.FlagHoverable
		}
		if in.onClick != nil || in.input.OnClick != nil || in.input.OnPointerDown != nil || in.input.OnPointerUp != nil || in.input.OnPointerCancel != nil {
			flags |= hit.FlagPressable
		}
		if in.input.OnCapture != nil || in.input.OnPointerDown != nil || in.input.OnPointerMove != nil {
			flags |= hit.FlagCapturable
		}
		if in.opaque {
			flags |= hit.FlagOpaque
		}
		if in.passThrough {
			flags |= hit.FlagPassThrough
		}
		if in.preserveFocus {
			flags |= hit.FlagPreserveFocus
		}
		if in.focusable && !in.focus.Disabled {
			flags |= hit.FlagFocusable
		}
		if in.hasDragSource {
			flags |= hit.FlagDraggable | hit.FlagCapturable | hit.FlagPressable
		}
		if in.hasDropTarget {
			flags |= hit.FlagDraggable
		}
		if in.input.OnScroll != nil {
			flags |= hit.FlagScrollable
		}
		if in.hasHitSlop {
			slop = [4]float32{in.hitSlop.Top, in.hitSlop.Right, in.hitSlop.Bottom, in.hitSlop.Left}
		}
		if in.hasCursor {
			cursor = in.cursor
		}
		if fn := in.input.CustomHit; fn != nil {
			if lx == 0 && ly == 0 {
				customHit = fn
			} else {
				ox, oy := lx, ly
				customHit = func(x, y float32) bool {
					return fn(x-ox, y-oy)
				}
			}
		}
	}

	var scrollX, scrollY motion.TrackID
	if hasScroll {
		cs := &v.coldScrolls[cl.scrollIdx]
		scrollX, scrollY = cs.trackX, cs.trackY
		flags |= hit.FlagScrollable
	}

	idx := v.surf.Hit()
	if idx == nil {
		return
	}
	alreadySynced := (hk != nil && hk.hasHitRegion) || (hasScroll && v.coldScrolls[cl.scrollIdx].hitSynced)

	var radii [4]float32
	if n.radius > 0 {
		radii = [4]float32{n.radius, n.radius, n.radius, n.radius}
	} else if n.coldPaint != 0 && v.coldPaints[n.coldPaint].flags&paintFlagCorners != 0 {
		radii = v.coldPaints[n.coldPaint].radii
	}

	reg := hit.Region{
		NodeID:     uint64(id),
		Layer:      layer,
		ScopeID:    uint32(n.scope),
		Owner:      v.hitOwner,
		ScrollX:    scrollX,
		ScrollY:    scrollY,
		Bounds:     geom.RectF{X: float64(lx), Y: float64(ly), W: float64(w), H: float64(h)},
		HitSlop:    slop,
		Radii:      radii,
		Cursor:     cursor,
		Flags:      flags,
		ZOrder:     regZ,
		HasHandler: hasHandler,
		CustomHit:  customHit,
	}

	if alreadySynced && idx.UpdateRegion(reg) {
		if hk != nil {
			hk.hasHitRegion = true
		}
		if hasScroll {
			v.coldScrolls[cl.scrollIdx].hitSynced = true
		}
		return
	}

	v.hitRegionOrder++
	reg.Order = v.hitRegionOrder
	idx.Add(reg)
	v.markHitSubtree(id)
	if !v.hitOrderFullDFS && !v.hitOrderDirty {
		if v.hitRegionOrder > (1<<30) || v.hasFollowingHitSibling(id) {
			v.hitOrderDirty = true
		}
	}
	if hk != nil {
		hk.hasHitRegion = true
	}
	if hasScroll {
		v.coldScrolls[cl.scrollIdx].hitSynced = true
	}
}

func (v *View) nodeWindowBounds(id NodeID) geom.RectF {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return geom.RectF{}
	}
	n := &v.nodes[id]
	w, h := float64(n.rect[2]), float64(n.rect[3])
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil {
			if reg, ok := idx.Find(uint64(id)); ok {
				if plan := v.surf.Scene().LastPlan(); plan != nil && int(reg.Layer) < len(plan.Layers) {
					lg := plan.Layers[reg.Layer]
					if lg.IsTransform3D() {
						xi := int(lg.Transform[0])
						if xi >= 0 && xi < len(plan.Transforms3D) {
							m := plan.Transforms3D[xi].M
							px, py, _, okP := scene.ProjectPoint(m, float32(reg.Bounds.X), float32(reg.Bounds.Y))
							if okP {
								return geom.RectF{X: float64(px), Y: float64(py), W: reg.Bounds.W, H: reg.Bounds.H}
							}
						}
					} else {
						m := lg.Transform
						x0 := float64(m[0])*reg.Bounds.X + float64(m[2])*reg.Bounds.Y + float64(m[4])
						y0 := float64(m[1])*reg.Bounds.X + float64(m[3])*reg.Bounds.Y + float64(m[5])
						return geom.RectF{X: x0, Y: y0, W: reg.Bounds.W, H: reg.Bounds.H}
					}
				}
			}
		}
	}
	wx, wy := v.nodeWorldOrigin(id)
	return geom.RectF{X: float64(wx), Y: float64(wy), W: w, H: h}
}

func (v *View) nodeLocalCoords(id NodeID, wx, wy float32) (float32, float32) {
	if v.surf != nil {
		if idx := v.surf.Hit(); idx != nil {
			if lx, ly, ok := idx.WorldToLocal(uint64(id), v.surf.Scene().LastPlan(), v.surf.DIPViewport(), wx, wy); ok {
				return lx, ly
			}
		}
	}
	ox, oy := v.nodeWorldOrigin(id)
	return wx - ox, wy - oy
}

func (v *View) pushEventPath(target NodeID) (base int, path []NodeID) {
	base = len(v.eventPathBuf)
	for cur := target; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		v.eventPathBuf = append(v.eventPathBuf, cur)
	}
	path = v.eventPathBuf[base:]
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return base, path
}

func (v *View) borrowInputEvent() (*InputEvent, int) {
	d := v.eventDepth
	v.eventDepth = d + 1
	if d >= len(v.eventScratch) {
		v.eventScratch = append(v.eventScratch, InputEvent{})
	}
	return &v.eventScratch[d], d
}

func (v *View) releaseInputEvent(d int) {
	v.eventScratch[d] = InputEvent{}
	v.eventDepth = d
}

func (v *View) fillInputEventBase(ie *InputEvent, ev geom.SurfaceEvent, target NodeID) {
	*ie = InputEvent{
		Target:      nodeKeySafe(v, target),
		Kind:        ev.Kind,
		WindowX:     float32(ev.X),
		WindowY:     float32(ev.Y),
		DX:          float32(ev.DX),
		DY:          float32(ev.DY),
		Button:      ev.Button,
		Buttons:     ev.Buttons,
		Clicks:      ev.Clicks,
		Pointer:     ev.Pointer,
		Key:         ev.Key,
		PhysicalKey: ev.PhysicalKey,
		Code:        ev.Code,
		Mods:        ev.Mods,
		Repeat:      ev.Repeat,
		Text:        ev.Text,
		ScrollPhase: ev.ScrollPhase,
		Precise:     ev.Precise,
		Momentum:    ev.Momentum,
		Timestamp:   ev.Timestamp,
		HoverSource: HoverPointer,
		v:           v,
		targetID:    target,
	}
}

func (in *nodeInteract) hasBubbleHandlerFor(kind geom.SurfaceEventKind) bool {
	switch kind {
	case geom.PointerMove:
		return in.input.OnPointerMove != nil
	case geom.PointerDown:
		return in.input.OnPointerDown != nil
	case geom.PointerUp, geom.AccessAction:
		return in.input.OnPointerUp != nil || in.onClick != nil || in.input.OnClick != nil
	case geom.PointerCancel:
		return in.input.OnPointerCancel != nil
	case geom.PointerScroll:
		return in.input.OnScroll != nil
	case geom.KeyPressed:
		return in.onKeyDown != nil || in.input.OnKeyDown != nil
	case geom.KeyReleased:
		return in.input.OnKeyUp != nil
	case geom.TextInput:
		return in.input.OnTextInput != nil
	default:
		return true
	}
}

func (v *View) dispatchInputPath(target NodeID, ev geom.SurfaceEvent, invoke func(*nodeInteract, *InputEvent)) (handled, prevented bool) {
	base, path := v.pushEventPath(target)
	if len(path) == 0 {
		v.eventPathBuf = v.eventPathBuf[:base]
		return false, false
	}
	pathLen := len(path)
	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, ev, target)
	needLocal := ev.Kind == geom.PointerMove || ev.Kind == geom.PointerDown ||
		ev.Kind == geom.PointerUp || ev.Kind == geom.PointerScroll || ev.Kind == geom.PointerCancel

	// Capture phase: root -> target.
	ie.Phase = PhaseCapture
	for i := 0; i < pathLen; i++ {
		nid := v.eventPathBuf[base+i]
		if in := v.nodeInteractIf(nid); in != nil && in.input.OnCapture != nil {
			ie.currentID = nid
			ie.Current = v.nodes[nid].key
			if needLocal {
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(nid, ie.WindowX, ie.WindowY)
			}
			in.input.OnCapture(ie)
			if ie.stopProp {
				h, p := ie.handled, ie.prevent
				v.releaseInputEvent(slot)
				v.eventPathBuf = v.eventPathBuf[:base]
				return h, p
			}
		}
	}

	// Target -> Bubble phase: target -> root.
	for i := pathLen - 1; i >= 0; i-- {
		nid := v.eventPathBuf[base+i]
		ie.Phase = PhaseBubble
		if i == pathLen-1 {
			ie.Phase = PhaseTarget
		}
		if in := v.nodeInteractIf(nid); in != nil && in.hasBubbleHandlerFor(ev.Kind) {
			ie.currentID = nid
			ie.Current = v.nodes[nid].key
			if needLocal {
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(nid, ie.WindowX, ie.WindowY)
			}
			invoke(in, ie)
			if ie.stopProp {
				h, p := ie.handled, ie.prevent
				v.releaseInputEvent(slot)
				v.eventPathBuf = v.eventPathBuf[:base]
				return h, p
			}
		}
	}
	h, p := ie.handled, ie.prevent
	v.releaseInputEvent(slot)
	v.eventPathBuf = v.eventPathBuf[:base]
	return h, p
}

func (v *View) removeFromHoverChains(id NodeID, fireExit bool) {
	if fireExit {
		if containsNodeID(v.hoverChain, id) {
			if in := v.nodeInteractIf(id); in != nil && (in.onHover != nil || in.input.OnPointerHover != nil) {
				if in.onHover != nil {
					in.onHover(false)
				}
				if in.input.OnPointerHover != nil {
					ie, slot := v.borrowInputEvent()
					*ie = InputEvent{
						Target:      nodeKeySafe(v, id),
						Current:     nodeKeySafe(v, id),
						Kind:        geom.PointerLeave,
						Phase:       PhaseTarget,
						WindowX:     v.lastPointerX,
						WindowY:     v.lastPointerY,
						HoverSource: HoverPointer,
						v:           v,
						targetID:    id,
						currentID:   id,
					}
					in.input.OnPointerHover(false, ie)
					v.releaseInputEvent(slot)
				}
			}
		}
		if containsNodeID(v.layoutHoverChain, id) {
			if in := v.nodeInteractIf(id); in != nil && in.input.OnLayoutHover != nil {
				ie, slot := v.borrowInputEvent()
				*ie = InputEvent{
					Target:      nodeKeySafe(v, id),
					Current:     nodeKeySafe(v, id),
					Kind:        geom.PointerLeave,
					Phase:       PhaseTarget,
					WindowX:     v.lastPointerX,
					WindowY:     v.lastPointerY,
					HoverSource: HoverLayout,
					v:           v,
					targetID:    id,
					currentID:   id,
				}
				in.input.OnLayoutHover(false, ie)
				v.releaseInputEvent(slot)
			}
		}
	}
	dst := v.hoverChain[:0]
	for _, x := range v.hoverChain {
		if x != id {
			dst = append(dst, x)
		}
	}
	v.hoverChain = dst

	ldst := v.layoutHoverChain[:0]
	for _, x := range v.layoutHoverChain {
		if x != id {
			ldst = append(ldst, x)
		}
	}
	v.layoutHoverChain = ldst
}

func (v *View) updatePointerHover(hitID NodeID, ev geom.SurfaceEvent) (consumed bool) {
	nextBase := len(v.nextHoverBuf)
	for cur := hitID; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		v.nextHoverBuf = append(v.nextHoverBuf, cur)
	}
	nextLen := len(v.nextHoverBuf) - nextBase

	prevBase := len(v.prevHoverScratch)
	v.prevHoverScratch = append(v.prevHoverScratch, v.hoverChain...)
	prevLen := len(v.prevHoverScratch) - prevBase

	v.hoverChain = append(v.hoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)
	if v.layoutHoverCount > 0 {
		// Sync layoutHoverChain silently on pointer move so only subsequent layout/scroll shifts fire OnLayoutHover.
		v.layoutHoverChain = append(v.layoutHoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)
	}

	ie, slot := v.borrowInputEvent()
	v.fillInputEventBase(ie, ev, hitID)
	ie.Phase = PhaseTarget
	ie.HoverSource = HoverPointer

	// Fire exits on ancestors no longer hovered (child-to-parent order).
	for i := 0; i < prevLen; i++ {
		oldID := v.prevHoverScratch[prevBase+i]
		next := v.nextHoverBuf[nextBase : nextBase+nextLen]
		if containsNodeID(next, oldID) {
			continue
		}
		if in := v.nodeInteractIf(oldID); in != nil && (in.input.OnPointerHover != nil || in.onHover != nil) {
			if in.onHover != nil {
				in.onHover(false)
			}
			if in.input.OnPointerHover != nil {
				ie.currentID = oldID
				ie.Current = v.nodes[oldID].key
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(oldID, ie.WindowX, ie.WindowY)
				in.input.OnPointerHover(false, ie)
			}
		}
	}

	// Fire enters on newly hovered ancestors (parent-to-child order).
	for i := nextLen - 1; i >= 0; i-- {
		newID := v.nextHoverBuf[nextBase+i]
		prev := v.prevHoverScratch[prevBase : prevBase+prevLen]
		if containsNodeID(prev, newID) {
			continue
		}
		if in := v.nodeInteractIf(newID); in != nil && (in.input.OnPointerHover != nil || in.onHover != nil) {
			if in.onHover != nil {
				in.onHover(true)
			}
			if in.input.OnPointerHover != nil {
				ie.currentID = newID
				ie.Current = v.nodes[newID].key
				ie.LocalX, ie.LocalY = v.nodeLocalCoords(newID, ie.WindowX, ie.WindowY)
				in.input.OnPointerHover(true, ie)
			}
		}
	}

	h := ie.handled
	v.releaseInputEvent(slot)
	v.nextHoverBuf = v.nextHoverBuf[:nextBase]
	v.prevHoverScratch = v.prevHoverScratch[:prevBase]
	return h
}

func (v *View) refreshLayoutHover(wx, wy float32) {
	if v.layoutHoverCount == 0 || !v.hasPointerPos || v.surf == nil {
		return
	}
	nextBase := len(v.nextHoverBuf)
	topModal := v.topModalPortal()
	for _, id := range v.layoutHoverNodes {
		if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
			continue
		}
		if topModal != nil && !v.isDescendantOrEqual(id, topModal.id) {
			continue
		}
		in := v.nodeInteractIf(id)
		if in == nil || !in.hasLayoutHover || in.passThrough || !v.isNodeVisibleInTree(id) || v.isNodeInExitingPresence(id) {
			continue
		}
		bounds, vis := v.nodeBoundsAndVisible(id)
		if vis.W <= 0 || vis.H <= 0 {
			continue
		}
		vx0 := float32(bounds.X + vis.X)
		vy0 := float32(bounds.Y + vis.Y)
		vx1 := vx0 + float32(vis.W)
		vy1 := vy0 + float32(vis.H)
		if wx >= vx0 && wx < vx1 && wy >= vy0 && wy < vy1 {
			v.nextHoverBuf = append(v.nextHoverBuf, id)
		}
	}
	nextLen := len(v.nextHoverBuf) - nextBase
	prevBase := len(v.prevHoverScratch)
	v.prevHoverScratch = append(v.prevHoverScratch, v.layoutHoverChain...)
	prevLen := len(v.prevHoverScratch) - prevBase

	var topID NodeID
	if nextLen > 0 {
		topID = v.nextHoverBuf[nextBase+nextLen-1]
	}
	v.layoutHoverChain = append(v.layoutHoverChain[:0], v.nextHoverBuf[nextBase:nextBase+nextLen]...)

	ie, slot := v.borrowInputEvent()
	*ie = InputEvent{
		Target:      nodeKeySafe(v, topID),
		Kind:        geom.PointerMove,
		Phase:       PhaseTarget,
		WindowX:     wx,
		WindowY:     wy,
		HoverSource: HoverLayout,
		v:           v,
		targetID:    topID,
	}

	next := v.nextHoverBuf[nextBase : nextBase+nextLen]
	for i := 0; i < prevLen; i++ {
		oldID := v.prevHoverScratch[prevBase+i]
		if containsNodeID(next, oldID) {
			continue
		}
		if in := v.nodeInteractIf(oldID); in != nil && in.input.OnLayoutHover != nil {
			bounds, _ := v.nodeBoundsAndVisible(oldID)
			ie.currentID = oldID
			ie.Current = v.nodes[oldID].key
			ie.LocalX = wx - float32(bounds.X)
			ie.LocalY = wy - float32(bounds.Y)
			in.input.OnLayoutHover(false, ie)
		}
	}
	prev := v.prevHoverScratch[prevBase : prevBase+prevLen]
	for i := 0; i < nextLen; i++ {
		newID := v.nextHoverBuf[nextBase+i]
		if containsNodeID(prev, newID) {
			continue
		}
		if in := v.nodeInteractIf(newID); in != nil && in.input.OnLayoutHover != nil {
			bounds, _ := v.nodeBoundsAndVisible(newID)
			ie.currentID = newID
			ie.Current = v.nodes[newID].key
			ie.LocalX = wx - float32(bounds.X)
			ie.LocalY = wy - float32(bounds.Y)
			in.input.OnLayoutHover(true, ie)
		}
	}
	v.releaseInputEvent(slot)
	v.nextHoverBuf = v.nextHoverBuf[:nextBase]
	v.prevHoverScratch = v.prevHoverScratch[:prevBase]
}

func (v *View) isNodeVisibleInTree(id NodeID) bool {
	for cur := id; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		n := &v.nodes[cur]
		if !n.isAlive() || !n.isVisible() {
			return false
		}
	}
	return true
}

func nodeKeySafe(v *View, id NodeID) NodeKey {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() {
		return 0
	}
	return v.nodes[id].key
}

func containsNodeID(list []NodeID, id NodeID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

func (v *View) hitTargetNode(reg hit.Region) NodeID {
	if v == nil || reg.Owner != v.hitOwner || reg.NodeID == 0 || int(reg.NodeID) >= len(v.nodes) {
		return 0
	}
	id := NodeID(reg.NodeID)
	if !v.nodes[id].isAlive() {
		return 0
	}
	return id
}

func (v *View) onEvent(s *engine.Surface, ev geom.SurfaceEvent) geom.EventOutcome {
	if v == nil || v.detached.Load() || s == nil {
		return geom.OutcomeIgnored
	}
	lh := s.LastHit()

	switch ev.Kind {
	case geom.PointerMove:
		v.lastPointerX = float32(ev.X)
		v.lastPointerY = float32(ev.Y)
		v.hasPointerPos = true
		if v.maybeStartDragOnMove(ev) {
			return geom.OutcomeHandled
		}
		if v.activeDrag.state.Active {
			v.updateInternalDragOver(ev)
			return geom.OutcomeHandled
		}
		var hoverHandled bool
		isCaptured := v.capturedNode != 0 || (s.Router() != nil && s.Router().Captured() != 0)
		if !isCaptured {
			var hitID NodeID
			if lh.HasHit {
				hitID = v.hitTargetNode(lh.Hit)
			}
			hoverHandled = v.updatePointerHover(hitID, ev)
		}
		var target NodeID
		if v.capturedNode != 0 {
			target = v.capturedNode
		} else if s.Router() != nil && s.Router().Captured() != 0 {
			capID := s.Router().Captured()
			if capID < uint64(len(v.nodes)) && v.nodes[capID].isAlive() && (!lh.HasHit || lh.Hit.Owner == v.hitOwner) {
				target = NodeID(capID)
			}
		} else if lh.HasHit {
			target = v.hitTargetNode(lh.Hit)
		}
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnPointerMove != nil {
					in.input.OnPointerMove(ie)
				}
			})
			if handled || hoverHandled {
				return geom.OutcomeHandled
			}
		} else if hoverHandled {
			return geom.OutcomeHandled
		}

	case geom.PointerLeave:
		v.hasPointerPos = false
		if v.updatePointerHover(0, ev) {
			return geom.OutcomeHandled
		}

	case geom.PointerDown:
		v.lastPointerX = float32(ev.X)
		v.lastPointerY = float32(ev.Y)
		v.hasPointerPos = true
		v.suppressNextTextInput = false
		var target NodeID
		if lh.HasHit && lh.Hit.NodeID != 0 {
			target = v.hitTargetNode(lh.Hit)
		}
		if ev.Button == 0 && v.maybeDismissTopPortalOutside(ev, lh, target) {
			return geom.OutcomeHandled
		}
		var handled, prevented bool
		if target != 0 {
			handled, prevented = v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnPointerDown != nil {
					in.input.OnPointerDown(ie)
				}
			})
		}
		focusChanged := false
		if ev.Button == 0 && !prevented {
			focusChanged = v.handlePointerDownFocus(target)
			v.armPendingDrag(target, ev)
		}
		if handled || focusChanged {
			return geom.OutcomeHandled
		}

	case geom.PointerUp:
		if ev.Button == 0 && v.activeDrag.state.Active {
			v.dropInternalDrag(ev)
			return geom.OutcomeHandled
		}
		var upHandled, upPrevented bool
		var target NodeID
		if v.capturedNode != 0 {
			target = v.capturedNode
		} else if lh.HasHit && lh.Hit.NodeID != 0 {
			target = v.hitTargetNode(lh.Hit)
		}
		if ev.Button == 0 {
			v.capturedNode = 0
			v.clearPendingDrag()
		}
		if target != 0 {
			upHandled, upPrevented = v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnPointerUp != nil {
					in.input.OnPointerUp(ie)
				}
			})
		}
		var clickHandled bool
		if !upPrevented && lh.ClickedNode != 0 && lh.HasHit && lh.Hit.Owner == v.hitOwner && lh.Hit.NodeID == lh.ClickedNode &&
			int(lh.ClickedNode) < len(v.nodes) && v.nodes[lh.ClickedNode].isAlive() {
			clickHandled, _ = v.dispatchInputPath(NodeID(lh.ClickedNode), ev, func(in *nodeInteract, ie *InputEvent) {
				if in.onClick != nil {
					in.onClick(ie)
				}
				if !ie.stopProp && in.input.OnClick != nil {
					in.input.OnClick(ie)
				}
			})
		}
		if ev.Button == 0 {
			var hoverHit NodeID
			if lh.HasHit {
				hoverHit = v.hitTargetNode(lh.Hit)
			}
			v.updatePointerHover(hoverHit, ev)
		}
		if upHandled || clickHandled {
			return geom.OutcomeHandled
		}

	case geom.PointerCancel, geom.SurfaceBlur:
		capTarget := v.capturedNode
		v.capturedNode = 0
		v.suppressNextTextInput = false
		if ev.Kind == geom.PointerCancel {
			v.cancelActiveDrag(false)
			target := capTarget
			if target == 0 && lh.HasHit && lh.Hit.NodeID != 0 {
				target = v.hitTargetNode(lh.Hit)
			}
			if target != 0 {
				handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
					if in.input.OnPointerCancel != nil {
						in.input.OnPointerCancel(ie)
					}
				})
				if handled {
					return geom.OutcomeHandled
				}
			}
		}
		if ev.Kind == geom.SurfaceBlur {
			v.hasPointerPos = false
			v.clearPendingDrag()
			if v.activeDrag.state.Active && !v.activeDrag.state.Payload.Native {
				v.cancelActiveDrag(false)
			}
			v.updatePointerHover(0, geom.SurfaceEvent{Kind: geom.PointerLeave, Timestamp: ev.Timestamp})
		}

	case geom.SurfaceFocus:
		if v.surf != nil && v.surf.Router() != nil && v.focusedNode != 0 && v.isNodeFocusable(v.focusedNode) {
			v.surf.Router().SetFocus(uint64(v.focusedNode), 0, v.surf.Bindings(), v.surf.Motion())
			v.syncTextInput()
		}

	case geom.AccessibilityOff:
		if v.accessSync != nil {
			v.accessSync.Flush(s)
		}

	case geom.PointerScroll:
		target := v.hitTargetNode(lh.Hit)
		if !lh.HasHit || target == 0 {
			return geom.OutcomeIgnored
		}
		handled, prevented := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
			if in.input.OnScroll != nil {
				in.input.OnScroll(ie)
			}
		})
		if !prevented {
			if v.applyScrollFallback(target, ev) {
				return geom.OutcomeHandled
			}
		}
		if handled {
			return geom.OutcomeHandled
		}

	case geom.KeyPressed:
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.onKeyDown != nil {
					in.onKeyDown(ie)
				}
				if !ie.stopProp && in.input.OnKeyDown != nil {
					in.input.OnKeyDown(ie)
				}
			})
			if handled {
				v.suppressNextTextInput = true
				return geom.OutcomeHandled
			}
		}
		if ev.Key == geom.KeyTab {
			if v.handleTabNavigation(ev.Mods&geom.ModShift != 0) {
				return geom.OutcomeHandled
			}
		}
		if ev.Key == geom.KeyEscape {
			if v.activeDrag.state.Active {
				v.cancelActiveDrag(true)
				return geom.OutcomeHandled
			}
			if v.dismissTopPortalOnEscape() {
				return geom.OutcomeHandled
			}
		}

	case geom.KeyReleased:
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, _ := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnKeyUp != nil {
					in.input.OnKeyUp(ie)
				}
			})
			if handled {
				return geom.OutcomeHandled
			}
		}

	case geom.TextInput:
		if v.suppressNextTextInput && !ev.Replace {
			v.suppressNextTextInput = false
			return geom.OutcomeHandled
		}
		v.suppressNextTextInput = false
		target := v.defaultKeyTarget(s)
		if target != 0 {
			handled, prevented := v.dispatchInputPath(target, ev, func(in *nodeInteract, ie *InputEvent) {
				if in.input.OnTextInput != nil {
					in.input.OnTextInput(ie)
				}
			})
			if prevented {
				return geom.OutcomeHandled
			}
			if v.handleTextInputIME(ev) || handled {
				return geom.OutcomeTextInput
			}
		} else if v.handleTextInputIME(ev) {
			return geom.OutcomeTextInput
		}

	case geom.TextComposition:
		v.suppressNextTextInput = false
		if v.handleTextCompositionIME(ev) {
			return geom.OutcomeTextInput
		}

	case geom.AccessAction:
		if v.handleAccessAction(ev) {
			return geom.OutcomeHandled
		}

	case geom.DataDragOver, geom.DataDragLeave, geom.DataDrop,
		geom.FileDragOver, geom.FileDragLeave, geom.FileDrop:
		return v.handleExternalDragEvent(ev)
	}

	return geom.OutcomeIgnored
}

func (v *View) defaultKeyTarget(s *engine.Surface) NodeID {
	topModal := v.topModalPortal()
	if v.focusedNode != 0 && int(v.focusedNode) < len(v.nodes) && v.nodes[v.focusedNode].isAlive() && v.isNodeVisibleInTree(v.focusedNode) {
		if topModal == nil || v.isDescendantOrEqual(v.focusedNode, topModal.id) {
			return v.focusedNode
		}
	}
	if s != nil && s.Router() != nil && s.Router().Focused() != 0 {
		fid := NodeID(s.Router().Focused())
		if int(fid) < len(v.nodes) && v.nodes[fid].isAlive() && v.isNodeVisibleInTree(fid) {
			if topModal == nil || v.isDescendantOrEqual(fid, topModal.id) {
				return fid
			}
		}
	}
	if topModal != nil {
		return topModal.id
	}
	if v.rootNode != 0 && int(v.rootNode) < len(v.nodes) {
		fc := v.nodes[v.rootNode].firstChild
		if fc != 0 && v.nodes[fc].nextSibling == 0 {
			return fc
		}
	}
	return v.rootNode
}

func (v *View) applyScrollFallback(start NodeID, ev geom.SurfaceEvent) bool {
	mot := v.surf.Motion()
	if mot == nil {
		return false
	}
	dtSec := float64(1.0 / 120.0)
	if ev.RefreshPeriod > 0 {
		dtSec = ev.RefreshPeriod.Seconds()
	}
	if ev.Timestamp > 0 {
		if v.lastScrollTS > 0 && ev.Timestamp > v.lastScrollTS {
			dtSec = min(max((ev.Timestamp-v.lastScrollTS).Seconds(), 0.002), 0.05)
		}
		v.lastScrollTS = ev.Timestamp
	}
	for cur := start; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		n := &v.nodes[cur]
		if n.layoutFlags&layoutFlagScroll != 0 && n.coldLayout != 0 {
			if scIdx := v.coldLayouts[n.coldLayout].scrollIdx; scIdx != 0 {
				cs := &v.coldScrolls[scIdx]
				applied := false
				if cs.trackX.IsValid() && (ev.DX != 0 || ev.ScrollPhase != geom.ScrollPhaseNone) {
					if mot.ApplyScrollMomentum(cs.trackX, float32(ev.DX), ev.ScrollPhase, ev.Precise, ev.Momentum, dtSec, nil) {
						applied = true
					}
				}
				if cs.trackY.IsValid() && (ev.DY != 0 || ev.ScrollPhase != geom.ScrollPhaseNone) {
					if mot.ApplyScrollMomentum(cs.trackY, float32(ev.DY), ev.ScrollPhase, ev.Precise, ev.Momentum, dtSec, nil) {
						applied = true
					}
				}
				if applied {
					v.surf.MarkDirty(geom.DirtyMotion)
					return true
				}
			}
		}
		if v.isPortalNode(cur) {
			break
		}
	}
	return false
}
