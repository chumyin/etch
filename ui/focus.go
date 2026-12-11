package ui

import (
	"cmp"
	"slices"

	"github.com/ekesti/etch/rt/hit"
)

type FocusNode struct {
	TabIndex                                       int
	Disabled, Trap, RestoreFocus, CaptureShortcuts bool
	OnFocus                                        func(visible bool)
	OnBlur                                         func()
}

type focusCandidate struct {
	id              NodeID
	tabIndex, order int
}

type focusTrapEntry struct {
	trapID, restoreID        NodeID
	restoreKey               NodeKey
	restoreVis, restoreFocus bool
}

type pendingFocusReq struct {
	key     NodeKey
	ref     *Ref
	opts    FocusOpts
	pending bool
}

func (v *View) isDescendantOrEqual(child, ancestor NodeID) bool {
	for cur := child; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if cur == ancestor {
			return true
		}
	}
	return false
}

func (v *View) isNodeFocusable(id NodeID) bool {
	if v == nil || !v.nodeAlive(id) || !v.isNodeVisibleInTree(id) || v.hdr(id).Flags&nodeFlagDisabled != 0 || v.hasExitingAncestor(id) {
		return false
	}
	if ti, ok := v.textInputs[id]; ok && ti.Client != nil {
		return true
	}
	in := v.nodeInteractIf(id)
	if in != nil && in.hasFocusNode && in.focusNode.Disabled {
		return false
	}
	return v.hdr(id).HitFlags&uint16(hit.FlagFocusable) != 0 ||
		(in != nil && (in.hasFocusNode || in.hasTabIndex || in.onFocus != nil || in.onBlur != nil))
}

func (v *View) nodeTabIndex(id NodeID) int {
	if in := v.nodeInteractIf(id); in != nil {
		if in.hasTabIndex {
			return in.tabIndex
		}
		if in.hasFocusNode {
			return in.focusNode.TabIndex
		}
	}
	return 0
}

func (v *View) nodeShowsFocus(id NodeID) bool {
	_, hasTI := v.textInputs[id]
	return id != 0 && v.focusedNode == id && (v.focusVisible || hasTI)
}

func (v *View) resolveNodeKey(key NodeKey) NodeID {
	for i := 1; v != nil && key != 0 && i < v.nodeLen(); i++ {
		if id := NodeID(i); v.hdr(id).isAlive() && v.hdr(id).Key == key {
			return id
		}
	}
	return 0
}

func (v *View) Focus(key NodeKey, opts ...FocusOpts) {
	var o FocusOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	if v != nil && !v.detached.Load() && key != 0 {
		v.setFocusedNode(v.resolveNodeKey(key), o, !o.Quiet)
	}
}
func (c *Ctx) Blur() {
	if c != nil {
		c.v.Blur()
	}
}
func (v *View) Blur() {
	if v != nil && !v.detached.Load() {
		v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
	}
}
func (v *View) FocusedKey() (NodeKey, bool) {
	return nodeKeySafe(v, v.focusedNode), v != nil && v.isNodeFocusable(v.focusedNode)
}
func (v *View) IsFocused(key NodeKey) bool {
	return v != nil && key != 0 && v.focusedNode != 0 && v.resolveNodeKey(key) == v.focusedNode && v.isNodeFocusable(v.focusedNode)
}
func (v *View) IsFocusVisible(k NodeKey) bool { return v.IsFocused(k) && v.focusVisible }
func (v *View) FocusWithin(key NodeKey) bool {
	return v != nil && key != 0 && v.focusedNode != 0 && v.isNodeFocusable(v.focusedNode) && v.isDescendantOrEqual(v.focusedNode, v.resolveNodeKey(key))
}
func (c *Ctx) FocusTakesText() bool { return c != nil && c.v.FocusTakesText() }
func (v *View) FocusTakesText() bool {
	return v != nil && v.focusedNode != 0 && v.isNodeFocusable(v.focusedNode) && v.textInputs[v.focusedNode].Client != nil
}

func (v *View) flushPendingFocus() {
	if !v.pendingFocus.pending {
		return
	}
	req := v.pendingFocus
	v.pendingFocus = pendingFocusReq{}
	if req.ref != nil {
		if id := req.ref.nodeID(); id != 0 {
			v.setFocusedNode(id, req.opts, !req.opts.Quiet)
		}
		return
	}
	v.Focus(req.key, req.opts)
}

func (v *View) setFocusedNode(next NodeID, opts FocusOpts, visible bool) bool {
	v.syncTrapStack(false)
	if next != 0 {
		v.realizeDeferredAncestors(next)
	}
	if next != 0 && !v.isNodeFocusable(next) {
		return false
	}
	prev, prevVis := v.focusedNode, v.focusVisible
	if prev == next && (next == 0 || prevVis == visible) {
		if next != 0 && !opts.PreventScroll {
			v.execScrollIntoViewID(next, ScrollIntoOpts{Margin: PadAll(8)})
		}
		return false
	}
	v.focusedNode, v.focusVisible = next, next != 0 && visible
	if v.surf != nil && v.surf.Router() != nil {
		var gen uint32
		if next != 0 {
			gen = v.hdr(next).Gen
		}
		v.surf.Router().SetFocused(uint64(next), gen)
	}
	if in := v.nodeInteractIf(prev); in != nil && prev != next {
		for _, fn := range [2]func(){in.focusNode.OnBlur, in.onBlur} {
			if fn != nil {
				fn()
				if v.focusedNode != next {
					return true
				}
			}
		}
	}
	if in := v.nodeInteractIf(next); in != nil {
		for _, fn := range [2]func(bool){in.focusNode.OnFocus, in.onFocus} {
			if fn != nil && v.focusedNode == next {
				fn(v.focusVisible)
			}
		}
	}
	if v.focusedNode == next && next != 0 && !opts.PreventScroll {
		v.execScrollIntoViewID(next, ScrollIntoOpts{Margin: PadAll(8)})
	}
	v.syncShortcutCapture()
	v.syncTextInput()
	if v.surf != nil && v.surf.AccessibilityOn() {
		v.surf.RequestWake()
	}
	return true
}

func (v *View) handlePointerDownFocus(target NodeID) bool {
	for cur := target; cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
		if v.hdr(cur).HitFlags&uint16(hit.FlagPreserveFocus) != 0 {
			return false
		}
		if v.isNodeFocusable(cur) {
			return v.setFocusedNode(cur, FocusOpts{Quiet: true, PreventScroll: true}, false)
		}
		if v.isModalPortalNode(cur) {
			break
		}
	}
	return v.focusedNode != 0 && v.setFocusedNode(0, FocusOpts{Quiet: true, PreventScroll: true}, false)
}

func (v *View) isTrapNode(id NodeID) (trap, restore bool) {
	if !v.nodeAlive(id) {
		return false, false
	}
	if v.hdr(id).Flags&nodeFlagFocusTrap != 0 {
		trap, restore = true, true
	} else if in := v.nodeInteractIf(id); in != nil && in.hasFocusNode && in.focusNode.Trap {
		trap, restore = true, in.focusNode.RestoreFocus
	} else {
		return false, false
	}
	if !v.isNodeVisibleInTree(id) {
		return false, false
	}
	return trap, restore
}

func (v *View) syncTrapStack(allowRestore bool) {
	if !v.hasFocusTraps && len(v.trapStack) == 0 {
		return
	}
	for i := len(v.trapStack) - 1; i >= 0; i-- {
		ent := v.trapStack[i]
		if ok, restore := v.isTrapNode(ent.trapID); ok {
			v.trapStack[i].restoreFocus = restore
			continue
		}
		v.trapStack = append(v.trapStack[:i], v.trapStack[i+1:]...)
		if allowRestore && ent.restoreFocus && (v.focusedNode == 0 || v.isDescendantOrEqual(v.focusedNode, ent.trapID)) {
			target := ent.restoreID
			if !v.isNodeFocusable(target) && ent.restoreKey != 0 {
				target = v.resolveNodeKey(ent.restoreKey)
			}
			v.setFocusedNode(target, FocusOpts{Quiet: !ent.restoreVis, PreventScroll: true}, ent.restoreVis)
		}
	}
	outTraps := v.focusTrapNodes[:0]
	for _, id := range v.focusTrapNodes {
		if !v.nodeAlive(id) {
			continue
		}
		isTrap, restore := v.isTrapNode(id)
		if !isTrap {
			if v.hdr(id).Flags&nodeFlagFocusTrap != 0 || (v.nodeInteractIf(id) != nil && v.nodeInteractIf(id).focusNode.Trap) {
				outTraps = append(outTraps, id)
			}
			continue
		}
		outTraps = append(outTraps, id)
		if j := slices.IndexFunc(v.trapStack, func(e focusTrapEntry) bool { return e.trapID == id }); j >= 0 {
			v.trapStack[j].restoreFocus = restore
		} else {
			v.trapStack = append(v.trapStack, focusTrapEntry{id, v.focusedNode, nodeKeySafe(v, v.focusedNode), v.focusVisible, restore})
		}
	}
	v.focusTrapNodes = outTraps
	v.hasFocusTraps = len(outTraps) > 0
}

func (v *View) activeTrapRoot() NodeID {
	v.syncTrapStack(false)
	var trapRoot NodeID
	for i := len(v.trapStack) - 1; i >= 0; i-- {
		if ok, _ := v.isTrapNode(v.trapStack[i].trapID); ok {
			trapRoot = v.trapStack[i].trapID
			break
		}
	}
	if topModal := v.topModalPortal(); topModal != nil {
		if trapRoot != 0 && v.isDescendantOrEqual(trapRoot, topModal.node) {
			return trapRoot
		}
		return topModal.node
	}
	return cmp.Or(trapRoot, v.rootNode)
}

func (v *View) handleTabNavigation(reverse bool) bool {
	trapRoot := v.activeTrapRoot()
	cands := v.focusOrderCache
	if v.focusOrderDirty || v.focusOrderTrap != trapRoot || cands == nil {
		cands = v.focusOrderCache[:0]
		order := 0
		var walk func(NodeID)
		walk = func(id NodeID) {
			if id == 0 || int(id) >= v.nodeLen() {
				return
			}
			hdr := v.hdr(id)
			if !hdr.isAlive() || hdr.Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
				return
			}
			if (hdr.InteractIdx != 0 || hdr.HitFlags&uint16(hit.FlagFocusable) != 0 || hdr.Flags&nodeFlagTextInput != 0) && hdr.Flags&nodeFlagDisabled == 0 {
				ti := 0
				focusable := hdr.HitFlags&uint16(hit.FlagFocusable) != 0 || (hdr.Flags&nodeFlagTextInput != 0 && v.textInputs[id].Client != nil)
				if idx := hdr.InteractIdx; idx != 0 {
					in := v.interactSlot(idx)
					disabled := in.hasFocusNode && in.focusNode.Disabled
					if !disabled && (focusable || in.hasFocusNode || in.hasTabIndex || in.onFocus != nil || in.onBlur != nil) {
						focusable = true
						if in.hasTabIndex {
							ti = in.tabIndex
						} else if in.hasFocusNode {
							ti = in.focusNode.TabIndex
						}
					} else {
						focusable = false
					}
				}
				if focusable && ti >= 0 {
					cands = append(cands, focusCandidate{id, ti, order})
					order++
				}
			}
			for ch := hdr.FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
				walk(ch)
			}
		}
		walk(trapRoot)
		slices.SortStableFunc(cands, func(a, b focusCandidate) int {
			if a.tabIndex != b.tabIndex {
				if a.tabIndex > 0 && (b.tabIndex <= 0 || a.tabIndex < b.tabIndex) {
					return -1
				}
				return 1
			}
			return a.order - b.order
		})
		if cands == nil {
			cands = []focusCandidate{}
		}
		v.focusOrderCache = cands
		if v.focusOrderIdx == nil {
			v.focusOrderIdx = make(map[NodeID]int, len(cands))
		} else {
			clear(v.focusOrderIdx)
		}
		for i, c := range cands {
			v.focusOrderIdx[c.id] = i
		}
		v.focusOrderTrap = trapRoot
		v.focusOrderDirty = false
	}
	if len(cands) == 0 {
		return false
	}
	curIdx, ok := -1, false
	if v.focusedNode != 0 && v.focusOrderIdx != nil {
		if idx, found := v.focusOrderIdx[v.focusedNode]; found {
			curIdx, ok = idx, true
		}
	}
	nextIdx := 0
	if reverse {
		nextIdx = len(cands) - 1
		if ok {
			nextIdx = (curIdx - 1 + len(cands)) % len(cands)
		}
	} else if ok {
		nextIdx = (curIdx + 1) % len(cands)
	}
	return v.setFocusedNode(cands[nextIdx].id, FocusOpts{}, true)
}

func (v *View) reconcileFocusState() {
	v.syncTrapStack(true)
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
	active := false
	if len(v.shortcutCaptureNodes) > 0 || v.shortcutCapCount > 0 {
		hasCap := func(in *interactNodeState) bool {
			return in != nil && (in.captureShortcuts || (in.hasFocusNode && in.focusNode.CaptureShortcuts))
		}
		for cur := v.focusedNode; !active && cur != 0 && v.nodeAlive(cur); cur = v.hdr(cur).Parent {
			active = v.hdr(cur).Flags&nodeFlagHidden == 0 && hasCap(v.nodeInteractIf(cur))
		}
		outCaps := v.shortcutCaptureNodes[:0]
		for _, id := range v.shortcutCaptureNodes {
			if !v.nodeAlive(id) || v.hdr(id).InteractIdx == 0 {
				continue
			}
			in := v.interactSlot(v.hdr(id).InteractIdx)
			if !hasCap(in) {
				continue
			}
			outCaps = append(outCaps, id)
			if !active && v.isNodeVisibleInTree(id) && !v.isNodeFocusable(id) {
				active = true
			}
		}
		v.shortcutCaptureNodes = outCaps
		v.shortcutCapCount = len(outCaps)
	}
	if active == v.lastShortcutCaptureActive {
		return
	}
	v.lastShortcutCaptureActive = active
	v.eachSurface(func(s any) {
		if sc, ok := s.(interface{ SetShortcutCapture(bool) }); ok {
			sc.SetShortcutCapture(active)
		}
	})
}
