package ui

import (
	"github.com/ekesti/etch/rt/binding"
	sysinput "github.com/ekesti/etch/sys/input"
	"time"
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
	Kind        sysinput.SurfaceEventKind
	LocalX      float32
	LocalY      float32
	WindowX     float32
	WindowY     float32
	DX          float32
	DY          float32
	Button      int
	Buttons     uint8
	Clicks      int
	Pointer     sysinput.PointerKind
	Key         sysinput.Key
	PhysicalKey sysinput.Key
	Code        sysinput.KeyCode
	Mods        sysinput.Modifiers
	Repeat      bool
	Text        string
	ScrollPhase sysinput.ScrollPhase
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
	OnClick          func(*InputEvent)
	OnPointerHover   func(entered bool, ev *InputEvent)
	OnLayoutHover    func(entered bool, ev *InputEvent)
	OnScroll         func(*InputEvent)
	OnPointerLookUp  func(*InputEvent)
	OnKeyDown        func(*InputEvent)
	OnKeyUp          func(*InputEvent)
	OnTextInput      func(*InputEvent)
	OnCommand        func(*InputEvent)
	OnCommandEnabled func(*InputEvent)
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
	onPointerDown    func(*InputEvent)
	onKeyDown        func(*InputEvent)
	cursor           sysinput.Cursor
	hasCursor        bool
	hasInput         bool
	hasHoverFn       bool
	hasLayoutHover   bool
	hasHitSlop       bool
	hitSlop          Edge
	opaque           bool
	passThrough      bool
	preserveFocus    bool
	wantFocusable    bool
	focusable        bool
	hasFocus         bool
	focusTrap        bool
	captureShortcuts bool
	hasDragSource    bool
	hasDropTarget    bool
	hasPortal        bool
	hasTextInput     bool
	hasHoverStyle    bool
	hasPressStyle    bool
	hasSpanClick     bool
	isGroup          bool
	dragWindow       bool
	groupFlags       binding.LookFlags
	groupLook        binding.LookID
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
		v.interacts = appendSlab(v.interacts, nodeInteract{})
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
	prevGroupLook := in.groupLook
	prevGroupFlags := in.groupFlags &^ binding.LookDisabled
	*in = nodeInteract{
		node:       hk.node,
		groupLook:  prevGroupLook,
		groupFlags: prevGroupFlags,
	}
}

func (v *View) freeNodeInteract(hk *nodeHook) {
	if hk.interactIdx == 0 {
		return
	}
	if v.capturedNode == hk.node {
		v.capturedNode = 0
		if v.surf != nil && v.surf.Router() != nil {
			v.surf.Router().ReleaseCapture()
		}
	}
	idx := hk.interactIdx
	in := &v.interacts[idx]
	v.onNodeFreedFocus(hk.node, in.focusTrap)
	v.onNodeRemovedDrag(hk.node)
	v.removeFromHoverChains(hk.node, false)
	v.removeFromPressedChain(hk.node)
	if in.groupLook != 0 && v.surf != nil && v.surf.Bindings() != nil {
		v.surf.Bindings().FreeLook(v.surf.Motion(), in.groupLook)
		in.groupLook = 0
		in.groupFlags = 0
	}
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
	if in.onHover != nil || in.onClick != nil || in.hasSpanClick || (in.focusable && !in.focus.Disabled) || in.hasDragSource || in.hasPortal || in.hasHoverStyle || in.hasPressStyle || in.isGroup || in.dragWindow {
		return true
	}
	inp := &in.input
	return inp.OnCapture != nil || inp.OnPointerDown != nil || in.onPointerDown != nil ||
		inp.OnPointerMove != nil || inp.OnPointerUp != nil || inp.OnPointerCancel != nil ||
		inp.OnClick != nil || inp.OnPointerHover != nil || inp.OnLayoutHover != nil ||
		inp.OnScroll != nil || inp.OnPointerLookUp != nil
}

func (in *nodeInteract) wantsHitRegion() bool {
	return in.wantsPointerHandler() || in.hasCursor || in.hasHitSlop || in.opaque ||
		in.passThrough || in.preserveFocus || in.focusable || in.hasDropTarget ||
		in.input.CustomHit != nil ||
		in.input.OnLayoutHover != nil || in.input.OnKeyDown != nil || in.onKeyDown != nil ||
		in.input.OnKeyUp != nil || in.input.OnTextInput != nil ||
		in.input.OnCommand != nil || in.input.OnCommandEnabled != nil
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

func (v *View) setNodeCursor(id NodeID, cur sysinput.Cursor) {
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

func (v *View) addNodeOnClick(id NodeID, fn func(*InputEvent)) {
	if fn == nil {
		return
	}
	in := v.allocNodeInteract(id)
	in.opaque = true
	if in.onClick == nil {
		in.onClick = fn
		return
	}
	prev := in.onClick
	in.onClick = func(ev *InputEvent) {
		prev(ev)
		fn(ev)
	}
}

func (v *View) setNodeSpanClick(id NodeID, has bool) {
	in := v.allocNodeInteract(id)
	in.hasSpanClick = has
	if has {
		in.opaque = true
	}
}

func (v *View) setNodeOnHover(id NodeID, fn func(bool)) {
	in := v.allocNodeInteract(id)
	in.onHover = fn
	in.hasHoverFn = fn != nil
}

func (v *View) addNodeOnHover(id NodeID, fn func(bool)) {
	if fn == nil {
		return
	}
	in := v.allocNodeInteract(id)
	if in.onHover == nil {
		in.onHover = fn
		in.hasHoverFn = true
		return
	}
	prev := in.onHover
	in.onHover = func(entered bool) {
		prev(entered)
		fn(entered)
	}
	in.hasHoverFn = true
}

func (v *View) setNodeOnKeyDown(id NodeID, fn func(*InputEvent)) {
	in := v.allocNodeInteract(id)
	in.onKeyDown = fn
}

func (v *View) addNodeOnPointerDown(id NodeID, fn func(*InputEvent)) {
	if fn == nil {
		return
	}
	in := v.allocNodeInteract(id)
	if in.onPointerDown == nil {
		in.onPointerDown = fn
		in.syncDerivedFlags(v)
		return
	}
	prev := in.onPointerDown
	in.onPointerDown = func(ev *InputEvent) {
		prev(ev)
		if !ev.stopProp {
			fn(ev)
		}
	}
	in.syncDerivedFlags(v)
}

func (v *View) addNodeOnKeyDown(id NodeID, fn func(*InputEvent)) {
	if fn == nil {
		return
	}
	in := v.allocNodeInteract(id)
	if in.onKeyDown == nil {
		in.onKeyDown = fn
		return
	}
	prev := in.onKeyDown
	in.onKeyDown = func(ev *InputEvent) {
		prev(ev)
		fn(ev)
	}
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
