package ui

import (
	"slices"
	"sync"
	"time"

	sysinput "github.com/ekesti/etch/sys/input"
)

type EventPhase uint8

const (
	PhaseCapture EventPhase = iota + 1
	PhaseTarget
	PhaseBubble
)

type HoverSource uint8

const (
	HoverPointer HoverSource = iota
	HoverLayout
)

type InputEvent struct {
	Phase                      EventPhase
	Target, Current            NodeKey
	Kind                       sysinput.SurfaceEventKind
	LocalX, LocalY             float32
	WindowX, WindowY, DX, DY   float32
	Button, Clicks             int
	Buttons                    uint8
	Pointer                    sysinput.PointerKind
	Key, PhysicalKey           sysinput.Key
	Code                       sysinput.KeyCode
	Mods                       sysinput.Modifiers
	Repeat, Precise, Momentum  bool
	Text                       string
	ScrollPhase                sysinput.ScrollPhase
	Timestamp                  time.Duration
	HoverSource                HoverSource
	v                          *View
	targetID, currentID        NodeID
	stopProp, prevent, handled bool
}

func (e *InputEvent) StopPropagation() {
	if e != nil {
		e.stopProp, e.handled = true, true
	}
}
func (e *InputEvent) PreventDefault() {
	if e != nil {
		e.prevent, e.handled = true, true
	}
}
func (e *InputEvent) Handled() bool { return e != nil && e.handled }
func (e *InputEvent) SetCapture() {
	if e != nil && e.v != nil && e.currentID != 0 {
		e.v.setCapturedNode(e.currentID)
	}
}
func (e *InputEvent) ReleaseCapture() {
	if e != nil && e.v != nil {
		e.v.setCapturedNode(0)
	}
}

type Input struct {
	OnCapture, OnPointerDown, OnPointerMove, OnPointerUp, OnPointerCancel func(*InputEvent)
	OnClick, OnScroll, OnPointerLookUp, OnKeyDown, OnKeyUp                func(*InputEvent)
	OnTextInput, OnCommand, OnCommandEnabled                              func(*InputEvent)
	OnPointerHover, OnLayoutHover                                         func(entered bool, ev *InputEvent)
	HitSlop                                                               Edge
	Opaque, PassThrough, PreserveFocus                                    bool
	CustomHit                                                             func(localX, localY float32) bool
}

type viewInputAux struct {
	captured         NodeID
	layoutHoverChain []NodeID
}

var inputAuxMap sync.Map

func (v *View) inputAux(create bool) *viewInputAux {
	if v == nil {
		return nil
	}
	if val, ok := inputAuxMap.Load(v); ok {
		return val.(*viewInputAux)
	}
	if !create {
		return nil
	}
	val, _ := inputAuxMap.LoadOrStore(v, &viewInputAux{})
	return val.(*viewInputAux)
}

func (v *View) setCapturedNode(id NodeID) {
	if aux := v.inputAux(id != 0); aux != nil {
		aux.captured = id
	}
}
func (v *View) capturedNodeID() NodeID {
	if aux := v.inputAux(false); aux != nil && v.nodeAlive(aux.captured) {
		return aux.captured
	}
	return 0
}
func (v *View) onMainSurface(fn func()) {
	if v == nil || v.surf == nil || fn == nil {
		return
	}
	if v.asyncL2.Load() && v.surf.HasConn() {
		v.surf.Post(fn)
		return
	}
	fn()
}

func (v *View) eachSurface(fn func(any)) {
	if v == nil || v.surf == nil || fn == nil {
		return
	}
	surf := v.surf
	v.onMainSurface(func() {
		fn(surf)
		if hs := surf.HostSurface(); hs != nil {
			fn(hs)
		}
	})
}
func (v *View) nodeInteractIf(id NodeID) *interactNodeState {
	if !v.nodeAlive(id) {
		return nil
	}
	idx := v.hdr(id).InteractIdx
	if idx == 0 || int(idx) >= v.interactPool.n {
		return nil
	}
	return v.interactSlot(idx)
}
func (v *View) resolveLiveNode(raw uint64, gen uint32) NodeID {
	if v == nil || raw == 0 || raw >= uint64(v.nodeLen()) {
		return 0
	}
	id := NodeID(raw)
	if !v.hdr(id).isAlive() || (gen != 0 && v.hdr(id).Gen != gen) {
		return 0
	}
	return id
}
func (v *View) isNodeVisibleInTree(id NodeID) bool {
	for cur := id; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		if v.hdr(cur).Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
			return false
		}
	}
	return id != 0 && v.nodeAlive(id)
}
func (v *View) isNodeDisabled(id NodeID) bool {
	if !v.nodeAlive(id) || v.hdr(id).Flags&nodeFlagDisabled != 0 {
		return true
	}
	in := v.nodeInteractIf(id)
	return in != nil && in.hasFocusNode && in.focusNode.Disabled
}
func nodeKeySafe(v *View, id NodeID) NodeKey {
	if v == nil || !v.nodeAlive(id) {
		return 0
	}
	return v.hdr(id).Key
}
func (v *View) borrowInputEvent() (*InputEvent, int) {
	slot := v.eventDepth
	if len(v.eventScratch) <= slot {
		v.eventScratch = append(v.eventScratch, InputEvent{})
	} else {
		v.eventScratch[slot] = InputEvent{}
	}
	v.eventDepth++
	return &v.eventScratch[slot], slot
}

func (v *View) releaseInputEvent(slot int) {
	if slot >= 0 && slot < len(v.eventScratch) {
		v.eventScratch[slot] = InputEvent{}
	}
	if v.eventDepth > slot {
		v.eventDepth = slot
	}
}

func containsNodeID(list []NodeID, id NodeID) bool { return slices.Contains(list, id) }
func removeNodeIDFromSlice(dst *[]NodeID, id NodeID) {
	*dst = slices.DeleteFunc(*dst, func(n NodeID) bool { return n == id })
}
