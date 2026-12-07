package ui

import (
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/sys/input"
	"slices"
)

// FocusNode configures keyboard/pointer focus participation, trap boundaries, and callbacks.
type FocusNode struct {
	TabIndex         int
	Disabled         bool
	Trap             bool
	RestoreFocus     bool
	CaptureShortcuts bool
	OnFocus          func(visible bool)
	OnBlur           func()
}

type focusCandidate struct {
	id       NodeID
	tabIndex int
	order    int
}

type focusTrapEntry struct {
	trapID       NodeID
	restoreID    NodeID
	restoreKey   NodeKey
	restoreVis   bool
	restoreFocus bool
}

type pendingFocusReq struct {
	key     NodeKey
	ref     *Ref
	opts    FocusOpts
	pending bool
}

func (v *View) setNodeFocusNode(id NodeID, fn FocusNode) {
	in := v.allocNodeInteract(id)
	prevCap := in.captureShortcuts
	in.focus = fn
	in.hasFocus = true
	in.wantFocusable = true
	in.focusable = !fn.Disabled
	in.focusTrap = fn.Trap
	in.captureShortcuts = fn.CaptureShortcuts
	if fn.CaptureShortcuts != prevCap {
		if fn.CaptureShortcuts {
			v.shortcutCaptureNodes = append(v.shortcutCaptureNodes, id)
		} else {
			removeNodeIDFromSlice(&v.shortcutCaptureNodes, id)
		}
	}
	if fn.Trap {
		v.ensureTrapEntry(id, fn.RestoreFocus)
	}
	v.syncNodeDisabledFlag(id, fn.Disabled)
}

func (v *View) setNodeFocusable(id NodeID) {
	in := v.allocNodeInteract(id)
	in.focus.Disabled = false
	in.hasFocus = true
	in.wantFocusable = true
	in.focusable = true
}

func (v *View) setNodeFocusTrap(id NodeID) {
	in := v.allocNodeInteract(id)
	in.focus.Trap = true
	in.focus.RestoreFocus = true
	in.focusTrap = true
	v.ensureTrapEntry(id, true)
}

func (v *View) setNodeTabIndex(idx int, id NodeID) {
	in := v.allocNodeInteract(id)
	in.focus.TabIndex = idx
	in.hasFocus = true
	in.wantFocusable = true
	if !in.focus.Disabled {
		in.focusable = true
	}
}

func (v *View) setNodeDisabled(id NodeID, disabled bool) {
	in := v.allocNodeInteract(id)
	in.focus.Disabled = disabled
	in.hasFocus = true
	in.focusable = !disabled && in.wantFocusable
	v.syncNodeDisabledFlag(id, disabled)
}

func (v *View) setNodeOnFocus(id NodeID, fn func(visible bool)) {
	in := v.allocNodeInteract(id)
	in.focus.OnFocus = fn
	in.hasFocus = true
	in.wantFocusable = true
	if !in.focus.Disabled {
		in.focusable = true
	}
}

func (v *View) setNodeOnBlur(id NodeID, fn func()) {
	in := v.allocNodeInteract(id)
	in.focus.OnBlur = fn
	in.hasFocus = true
	in.wantFocusable = true
	if !in.focus.Disabled {
		in.focusable = true
	}
}

func (v *View) setNodeCaptureShortcuts(id NodeID, on bool) {
	in := v.allocNodeInteract(id)
	prevCap := in.captureShortcuts
	in.focus.CaptureShortcuts = on
	in.captureShortcuts = on
	if on != prevCap {
		if on {
			v.shortcutCaptureNodes = append(v.shortcutCaptureNodes, id)
		} else {
			removeNodeIDFromSlice(&v.shortcutCaptureNodes, id)
		}
	}
}

func (v *View) ensureTrapEntry(id NodeID, restore bool) {
	for i := range v.trapStack {
		if v.trapStack[i].trapID == id {
			v.trapStack[i].restoreFocus = restore
			return
		}
	}
	if v.focusedNode != 0 {
		v.ensureNodeKeyIndexed(v.focusedNode)
	}
	v.trapStack = append(v.trapStack, focusTrapEntry{
		trapID:       id,
		restoreID:    v.focusedNode,
		restoreKey:   nodeKeySafe(v, v.focusedNode),
		restoreVis:   v.focusVisible,
		restoreFocus: restore,
	})
}

func (v *View) onNodeHiddenFocus(id NodeID) {
	v.popTrapEntry(id, true)
	if v.focusedNode == id {
		v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
	}
}

func (v *View) onNodeFreedFocus(id NodeID, wasTrap bool) {
	if wasTrap {
		v.popTrapEntry(id, true)
	}
	if v.focusedNode == id {
		v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
	}
}

func (v *View) popTrapEntry(id NodeID, tryRestore bool) {
	for i := len(v.trapStack) - 1; i >= 0; i-- {
		if v.trapStack[i].trapID != id {
			continue
		}
		ent := v.trapStack[i]
		v.trapStack = append(v.trapStack[:i], v.trapStack[i+1:]...)
		if tryRestore && ent.restoreFocus && (v.focusedNode == 0 || v.isDescendantOrEqual(v.focusedNode, id)) {
			target := ent.restoreID
			if !v.isNodeFocusable(target) && ent.restoreKey != 0 {
				if v.keyToNode != nil {
					target = v.keyToNode[ent.restoreKey]
				}
			}
			if v.isNodeFocusable(target) {
				if len(v.ctx.buildFrames) > 0 && ent.restoreKey != 0 {
					v.pendingFocus = pendingFocusReq{
						key:     ent.restoreKey,
						opts:    FocusOpts{Quiet: !ent.restoreVis, PreventScroll: true},
						pending: true,
					}
					if v.surf != nil {
						v.surf.MarkDirty(input.DirtyLayout)
					}
				} else {
					v.setFocusedNode(target, FocusOpts{Quiet: !ent.restoreVis, PreventScroll: true}, ent.restoreVis)
				}
			}
		}
		return
	}
}

func (v *View) isDescendantOrEqual(child, ancestor NodeID) bool {
	for cur := child; cur != 0 && int(cur) < len(v.nodes); cur = v.nodes[cur].parent {
		if cur == ancestor {
			return true
		}
	}
	return false
}

func (v *View) isNodeFocusable(id NodeID) bool {
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() || !v.isNodeVisibleInTree(id) || v.isNodeInExitingPresence(id) {
		return false
	}
	in := v.nodeInteractIf(id)
	return in != nil && in.focusable && !in.focus.Disabled
}

func (v *View) nodeShowsFocus(id NodeID) bool {
	if id == 0 || v.focusedNode != id {
		return false
	}
	if v.focusVisible {
		return true
	}
	in := v.nodeInteractIf(id)
	return in != nil && in.hasTextInput
}

// Focus moves keyboard focus to the node registered with key.
// Calling Focus during build queues a same-frame post-layout focus transition.
func (c *Ctx) Focus(key NodeKey, opts ...FocusOpts) {
	if c == nil || c.v == nil || key == 0 {
		return
	}
	var o FocusOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if len(c.buildFrames) > 0 {
		c.v.pendingFocus = pendingFocusReq{key: key, opts: o, pending: true}
		if c.v.surf != nil {
			c.v.surf.MarkDirty(input.DirtyLayout)
		}
		return
	}
	c.v.Focus(key, opts...)
}

// Focus moves keyboard focus to the node registered with key immediately.
func (v *View) Focus(key NodeKey, opts ...FocusOpts) {
	if v == nil || v.detached.Load() || key == 0 {
		return
	}
	var o FocusOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	id := NodeID(0)
	if v.keyToNode != nil {
		id = v.keyToNode[key]
	}
	if id == 0 || !v.isNodeFocusable(id) {
		return
	}
	v.setFocusedNode(id, o, !o.Quiet)
}

// Blur clears the currently focused node, if any.
func (c *Ctx) Blur() {
	if c != nil && c.v != nil {
		c.v.Blur()
	}
}

// Blur clears the currently focused node, if any.
func (v *View) Blur() {
	if v == nil || v.detached.Load() {
		return
	}
	v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
}

// FocusedKey returns the NodeKey of the currently focused node, if one is focused.
func (c *Ctx) FocusedKey() (NodeKey, bool) {
	if c == nil || c.v == nil {
		return 0, false
	}
	return c.v.FocusedKey()
}

// FocusedKey returns the NodeKey of the currently focused node, if one is focused.
func (v *View) FocusedKey() (NodeKey, bool) {
	if v == nil || !v.isNodeFocusable(v.focusedNode) {
		return 0, false
	}
	return v.nodes[v.focusedNode].key, true
}

// IsFocused reports whether the node registered with key currently holds focus.
func (c *Ctx) IsFocused(key NodeKey) bool {
	return c != nil && c.v != nil && c.v.IsFocused(key)
}

// IsFocused reports whether the node registered with key currently holds focus.
func (v *View) IsFocused(key NodeKey) bool {
	if v == nil || key == 0 || v.focusedNode == 0 || v.keyToNode == nil {
		return false
	}
	return v.keyToNode[key] == v.focusedNode && v.isNodeFocusable(v.focusedNode)
}

// IsFocusVisible reports whether focus should display keyboard focus rings for key.
func (c *Ctx) IsFocusVisible(key NodeKey) bool {
	return c != nil && c.v != nil && c.v.IsFocusVisible(key)
}

// IsFocusVisible reports whether focus should display keyboard focus rings for key.
func (v *View) IsFocusVisible(key NodeKey) bool {
	return v.IsFocused(key) && v.focusVisible
}

// FocusWithin reports whether the currently focused node is key or a descendant of key.
func (c *Ctx) FocusWithin(key NodeKey) bool {
	return c != nil && c.v != nil && c.v.FocusWithin(key)
}

// FocusWithin reports whether the currently focused node is key or a descendant of key.
func (v *View) FocusWithin(key NodeKey) bool {
	if v == nil || key == 0 || v.focusedNode == 0 || v.keyToNode == nil || !v.isNodeFocusable(v.focusedNode) {
		return false
	}
	anc := v.keyToNode[key]
	if anc == 0 {
		return false
	}
	return v.isDescendantOrEqual(v.focusedNode, anc)
}

// FocusTakesText reports whether the currently focused node accepts text input.
func (c *Ctx) FocusTakesText() bool {
	return c != nil && c.v != nil && c.v.FocusTakesText()
}

// FocusTakesText reports whether the currently focused node accepts text input.
func (v *View) FocusTakesText() bool {
	if v == nil || v.focusedNode == 0 || !v.isNodeFocusable(v.focusedNode) {
		return false
	}
	in := v.nodeInteractIf(v.focusedNode)
	return in != nil && in.hasTextInput
}

func (v *View) flushPendingFocus() {
	if !v.pendingFocus.pending {
		return
	}
	req := v.pendingFocus
	v.pendingFocus = pendingFocusReq{}
	if req.ref != nil {
		if id := req.ref.nodeID(); id != 0 && v.isNodeFocusable(id) {
			v.setFocusedNode(id, req.opts, !req.opts.Quiet)
		}
		return
	}
	v.Focus(req.key, req.opts)
}

func (v *View) setFocusedNode(next NodeID, opts FocusOpts, visible bool) bool {
	if next != 0 && !v.isNodeFocusable(next) {
		return false
	}
	prev := v.focusedNode
	prevVis := v.focusVisible
	if prev == next && (next == 0 || prevVis == visible) {
		if next != 0 && !opts.PreventScroll {
			v.execScrollIntoViewID(next, ScrollIntoOpts{Margin: PadAll(8)})
		}
		return false
	}

	v.focusedNode = next
	v.focusVisible = next != 0 && visible

	if prev != 0 && prev != next {
		v.setNodeInteractiveFlag(prev, binding.LookFocused, false)
	}
	if next != 0 {
		v.setNodeInteractiveFlag(next, binding.LookFocused, v.nodeShowsFocus(next))
	}

	if v.surf != nil && v.surf.Router() != nil {
		v.surf.Router().SetFocus(uint64(next), 0, v.surf.Bindings(), v.surf.Motion())
	}

	if prev != 0 && prev != next {
		if in := v.nodeInteractIf(prev); in != nil && in.focus.OnBlur != nil {
			in.focus.OnBlur()
			if v.focusedNode != next {
				return true
			}
		}
	}
	if next != 0 {
		if in := v.nodeInteractIf(next); in != nil && in.focus.OnFocus != nil {
			in.focus.OnFocus(v.focusVisible)
		}
		if v.focusedNode == next && !opts.PreventScroll {
			v.execScrollIntoViewID(next, ScrollIntoOpts{Margin: PadAll(8)})
		}
	}

	v.syncShortcutCapture()
	v.syncTextInput()
	if v.surf != nil && v.surf.AccessibilityOn() {
		v.surf.MarkDirty(input.DirtyAccess)
	}
	return true
}

func (v *View) handlePointerDownFocus(target NodeID) bool {
	for cur := target; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		in := v.nodeInteractIf(cur)
		if in != nil {
			if in.preserveFocus {
				return false
			}
			if in.focusable && !in.focus.Disabled {
				return v.setFocusedNode(cur, FocusOpts{Quiet: true, PreventScroll: true}, false)
			}
			if in.hasPortal {
				if po := in.portalAt(v); po != nil && po.Modal {
					break
				}
			}
		}
	}
	if v.focusedNode != 0 {
		return v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
	}
	return false
}

func (v *View) activeTrapRoot() NodeID {
	var trapRoot NodeID
	for i := len(v.trapStack) - 1; i >= 0; i-- {
		tid := v.trapStack[i].trapID
		if tid != 0 && int(tid) < len(v.nodes) && v.nodes[tid].isAlive() && v.isNodeVisibleInTree(tid) {
			in := v.nodeInteractIf(tid)
			if in != nil && in.focusTrap {
				trapRoot = tid
				break
			}
		}
	}
	if topModal := v.topModalPortal(); topModal != nil {
		if trapRoot != 0 && v.isDescendantOrEqual(trapRoot, topModal.id) {
			return trapRoot
		}
		return topModal.id
	}
	if trapRoot != 0 {
		return trapRoot
	}
	return v.rootNode
}

func (v *View) collectFocusCandidates(root NodeID) []focusCandidate {
	dst := v.focusOrderScratch[:0]
	order := 0
	var walk func(id NodeID)
	walk = func(id NodeID) {
		if id == 0 || int(id) >= len(v.nodes) {
			return
		}
		n := &v.nodes[id]
		if !n.isAlive() || !n.isVisible() || v.isNodeInExitingPresence(id) {
			return
		}
		if in := v.nodeInteractIf(id); in != nil && in.focusable && !in.focus.Disabled && in.focus.TabIndex >= 0 {
			dst = append(dst, focusCandidate{id: id, tabIndex: in.focus.TabIndex, order: order})
			order++
		}
		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			walk(ch)
		}
	}
	walk(root)
	slices.SortStableFunc(dst, func(a, b focusCandidate) int {
		if a.tabIndex != b.tabIndex {
			// Positive TabIndex > 0 comes first ascending; 0 comes after.
			if a.tabIndex > 0 && b.tabIndex > 0 {
				if a.tabIndex < b.tabIndex {
					return -1
				}
				return 1
			}
			if a.tabIndex > 0 {
				return -1
			}
			if b.tabIndex > 0 {
				return 1
			}
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
	v.focusOrderScratch = dst
	return dst
}

func (v *View) handleTabNavigation(reverse bool) bool {
	trapRoot := v.activeTrapRoot()
	cands := v.collectFocusCandidates(trapRoot)
	if len(cands) == 0 {
		return false
	}
	curIdx := -1
	for i := range cands {
		if cands[i].id == v.focusedNode {
			curIdx = i
			break
		}
	}
	var nextIdx int
	if curIdx < 0 {
		if reverse {
			nextIdx = len(cands) - 1
		} else {
			nextIdx = 0
		}
	} else if reverse {
		nextIdx = (curIdx - 1 + len(cands)) % len(cands)
	} else {
		nextIdx = (curIdx + 1) % len(cands)
	}
	return v.setFocusedNode(cands[nextIdx].id, FocusOpts{Quiet: false, PreventScroll: false}, true)
}

func (v *View) reconcileFocusState() {
	// Pop any traps that lost FocusTrap flag on rebuild or became invisible.
	for i := len(v.trapStack) - 1; i >= 0; i-- {
		tid := v.trapStack[i].trapID
		in := v.nodeInteractIf(tid)
		if tid == 0 || int(tid) >= len(v.nodes) || !v.nodes[tid].isAlive() || !v.isNodeVisibleInTree(tid) || v.isNodeInExitingPresence(tid) || in == nil || !in.focusTrap {
			v.popTrapEntry(tid, true)
		}
	}
	if v.focusedNode != 0 && !v.isNodeFocusable(v.focusedNode) {
		v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
		return
	}
	v.syncShortcutCapture()
}

func (v *View) syncShortcutCapture() {
	if v.surf == nil {
		return
	}
	if len(v.shortcutCaptureNodes) == 0 {
		v.surf.SetShortcutCapture(false)
		return
	}
	active := false
	// Active if focused node (or any alive ancestor) enables CaptureShortcuts.
	for cur := v.focusedNode; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		if v.isNodeInExitingPresence(cur) {
			continue
		}
		if in := v.nodeInteractIf(cur); in != nil && in.captureShortcuts {
			active = true
			break
		}
	}
	// Also active if a visible non-focusable container enables CaptureShortcuts while mounted.
	if !active {
		for _, id := range v.shortcutCaptureNodes {
			in := v.nodeInteractIf(id)
			if in != nil && in.captureShortcuts && !in.hasFocus && v.isNodeVisibleInTree(id) && !v.isNodeInExitingPresence(id) {
				active = true
				break
			}
		}
	}
	v.surf.SetShortcutCapture(active)
}
