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
	nextID := v.focus.nextFocusNode(v, trapRoot, v.focusedNode, reverse)
	if nextID == 0 {
		return false
	}
	return v.setFocusedNode(nextID, FocusOpts{}, true)
}

const (
	focusMetaInTree uint8 = 1 << iota
	focusMetaSelfFocus
	focusMetaHidden
	focusMetaDirtyNode
	focusMetaDirtyStruct
	focusMetaReordered
)

type focusNodeMeta struct {
	enterTok     uint32
	exitTok      uint32
	detachedRoot uint32
	posIdx       uint32
	tabIndex     int32
	flags        uint8
}

type etNode struct {
	left, right, parent uint32
	prio                uint64
	nodeID              NodeID
	size                uint32
	sum0                uint32
	sumPos              uint32
	w0                  uint8
	wPos                uint8
	isExit              uint8
}

type posNode struct {
	left, right, parent uint32
	prio                uint64
	nodeID              NodeID
	tabIndex            int32
	size                uint32
}

type focusBuildFrame struct {
	id        NodeID
	nextChild NodeID
	exitTok   uint32
}

type trapPosCand struct {
	id       NodeID
	tabIndex int32
	etPos    uint32
}

type focusOrderIndex struct {
	metas          pagedTable[focusNodeMeta]
	etNodes        pagedTable[etNode]
	posNodes       pagedTable[posNode]
	freeET         []uint32
	freePos        []uint32
	dirtyNodes     []NodeID
	dirtyParents   []NodeID
	buildStack     []focusBuildFrame
	spine          []uint32
	walkStack      []uint32
	posScratch     []NodeID
	trapPosScratch []trapPosCand
	mainRoot       uint32
	posRoot        uint32
	rootNode       NodeID
	prioSeq        uint64
	etEpoch        uint64
	posEpoch       uint64
	cachedETEpoch  uint64
	cachedPosEpoch uint64
	cachedTrapRoot NodeID
	initialized    bool
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (f *focusOrderIndex) nextPrio() uint64 {
	f.prioSeq++
	return splitmix64(f.prioSeq)
}

func (f *focusOrderIndex) ensureSentinels() {
	if f.etNodes.len() == 0 {
		f.etNodes.appendZeroed()
	}
	if f.posNodes.len() == 0 {
		f.posNodes.appendZeroed()
	}
}

func (f *focusOrderIndex) ensureMeta(id NodeID) *focusNodeMeta {
	if int(id) >= f.metas.len() {
		f.metas.ensure(int(id) + 1)
	}
	return f.metas.at(int(id))
}

func (f *focusOrderIndex) meta(id NodeID) *focusNodeMeta {
	return f.metas.at(int(id))
}

func (f *focusOrderIndex) metaIf(id NodeID) *focusNodeMeta {
	if id == 0 || int(id) >= f.metas.len() {
		return nil
	}
	return f.metas.at(int(id))
}

func (f *focusOrderIndex) reset() {
	for i := range f.metas.pages {
		clear(f.metas.pages[i][:])
	}
	f.metas.n = 0
	for i := range f.etNodes.pages {
		clear(f.etNodes.pages[i][:])
	}
	f.etNodes.n = 0
	for i := range f.posNodes.pages {
		clear(f.posNodes.pages[i][:])
	}
	f.posNodes.n = 0
	f.freeET = f.freeET[:0]
	f.freePos = f.freePos[:0]
	f.dirtyNodes = f.dirtyNodes[:0]
	f.dirtyParents = f.dirtyParents[:0]
	f.buildStack = f.buildStack[:0]
	f.spine = f.spine[:0]
	f.walkStack = f.walkStack[:0]
	f.posScratch = f.posScratch[:0]
	f.trapPosScratch = f.trapPosScratch[:0]
	f.mainRoot = 0
	f.posRoot = 0
	f.rootNode = 0
	f.etEpoch++
	f.posEpoch++
	f.cachedTrapRoot = 0
	f.initialized = false
}

func (v *View) markFocusNode(id NodeID) {
	if v == nil || id == 0 || !v.focus.initialized {
		return
	}
	m := v.focus.ensureMeta(id)
	if m.flags&focusMetaDirtyNode == 0 {
		m.flags |= focusMetaDirtyNode
		v.focus.dirtyNodes = append(v.focus.dirtyNodes, id)
	}
}

func (v *View) markFocusParent(id NodeID, reordered bool) {
	if v == nil || id == 0 || !v.focus.initialized {
		return
	}
	m := v.focus.metaIf(id)
	if m == nil || m.flags&focusMetaInTree == 0 {
		return
	}
	if reordered {
		m.flags |= focusMetaReordered
	}
	if m.flags&focusMetaDirtyStruct == 0 {
		m.flags |= focusMetaDirtyStruct
		v.focus.dirtyParents = append(v.focus.dirtyParents, id)
	}
}

func (v *View) focusUnmountNode(id NodeID) {
	if v == nil || id == 0 || !v.focus.initialized {
		return
	}
	f := &v.focus
	if id == f.rootNode {
		f.reset()
		return
	}
	m := f.metaIf(id)
	if m == nil {
		return
	}
	if m.flags&focusMetaInTree == 0 {
		m.flags &^= (focusMetaDirtyNode | focusMetaDirtyStruct | focusMetaReordered)
		return
	}
	if m.detachedRoot != 0 {
		sub := m.detachedRoot
		m.detachedRoot = 0
		f.freeETSubtree(sub, false)
		return
	}
	root, posL := f.etRootAndPos(m.enterTok)
	_, posR := f.etRootAndPos(m.exitTok)
	globallyVisible := root == f.mainRoot
	a, bc := f.etSplit(root, posL)
	cut, c := f.etSplit(bc, posR-posL+1)
	newRoot := f.etJoin(a, c)
	f.writeBackRoot(v, v.hdr(id).Parent, root, newRoot)
	f.etEpoch++
	f.freeETSubtree(cut, globallyVisible)
}

func (f *focusOrderIndex) allocET(id NodeID, w0, wPos, isExit uint8) uint32 {
	var x uint32
	if n := len(f.freeET); n > 0 {
		x = f.freeET[n-1]
		f.freeET = f.freeET[:n-1]
	} else {
		x = uint32(f.etNodes.appendZeroed())
	}
	*f.etNodes.at(int(x)) = etNode{
		prio:   f.nextPrio(),
		nodeID: id,
		size:   1,
		sum0:   uint32(w0),
		sumPos: uint32(wPos),
		w0:     w0,
		wPos:   wPos,
		isExit: isExit,
	}
	return x
}

func (f *focusOrderIndex) freeETNode(x uint32) {
	*f.etNodes.at(int(x)) = etNode{}
	f.freeET = append(f.freeET, x)
}

func (f *focusOrderIndex) pullET(x uint32) {
	n := f.etNodes.at(int(x))
	l := f.etNodes.at(int(n.left))
	r := f.etNodes.at(int(n.right))
	n.size = l.size + r.size + 1
	n.sum0 = l.sum0 + r.sum0 + uint32(n.w0)
	n.sumPos = l.sumPos + r.sumPos + uint32(n.wPos)
	if n.left != 0 {
		l.parent = x
	}
	if n.right != 0 {
		r.parent = x
	}
}

func (f *focusOrderIndex) etSplit(t uint32, k int) (uint32, uint32) {
	if t == 0 {
		return 0, 0
	}
	if k <= 0 {
		f.etNodes.at(int(t)).parent = 0
		return 0, t
	}
	tn := f.etNodes.at(int(t))
	if k >= int(tn.size) {
		tn.parent = 0
		return t, 0
	}
	lSize := int(f.etNodes.at(int(tn.left)).size)
	if k <= lSize {
		ll, lr := f.etSplit(tn.left, k)
		tn.left = lr
		f.pullET(t)
		tn.parent = 0
		return ll, t
	}
	rl, rr := f.etSplit(tn.right, k-lSize-1)
	tn.right = rl
	f.pullET(t)
	tn.parent = 0
	return t, rr
}

func (f *focusOrderIndex) etJoin(l, r uint32) uint32 {
	if l == 0 {
		if r != 0 {
			f.etNodes.at(int(r)).parent = 0
		}
		return r
	}
	if r == 0 {
		f.etNodes.at(int(l)).parent = 0
		return l
	}
	ln := f.etNodes.at(int(l))
	rn := f.etNodes.at(int(r))
	var res uint32
	if ln.prio >= rn.prio {
		ln.right = f.etJoin(ln.right, r)
		f.pullET(l)
		res = l
	} else {
		rn.left = f.etJoin(l, rn.left)
		f.pullET(r)
		res = r
	}
	f.etNodes.at(int(res)).parent = 0
	return res
}

func (f *focusOrderIndex) etRootAndPos(x uint32) (uint32, int) {
	cur := x
	xn := f.etNodes.at(int(cur))
	pos := int(f.etNodes.at(int(xn.left)).size)
	for p := xn.parent; p != 0; {
		pn := f.etNodes.at(int(p))
		if cur == pn.right {
			pos += int(f.etNodes.at(int(pn.left)).size) + 1
		}
		cur = p
		p = pn.parent
	}
	return cur, pos
}

func (f *focusOrderIndex) etRanks(x uint32) (root uint32, rank0, rankPos int) {
	cur := x
	xn := f.etNodes.at(int(cur))
	rank0 = int(f.etNodes.at(int(xn.left)).sum0)
	rankPos = int(f.etNodes.at(int(xn.left)).sumPos)
	for p := xn.parent; p != 0; {
		pn := f.etNodes.at(int(p))
		if cur == pn.right {
			ln := f.etNodes.at(int(pn.left))
			rank0 += int(ln.sum0) + int(pn.w0)
			rankPos += int(ln.sumPos) + int(pn.wPos)
		}
		cur = p
		p = pn.parent
	}
	return cur, rank0, rankPos
}

func (f *focusOrderIndex) etSelect0(root uint32, k int) NodeID {
	cur := root
	for cur != 0 {
		n := f.etNodes.at(int(cur))
		lSum := int(f.etNodes.at(int(n.left)).sum0)
		if k < lSum {
			cur = n.left
		} else if k == lSum && n.w0 != 0 {
			return n.nodeID
		} else {
			k -= lSum + int(n.w0)
			cur = n.right
		}
	}
	return 0
}

func (f *focusOrderIndex) etUpdateWeight(x uint32, w0, wPos uint8) uint32 {
	xn := f.etNodes.at(int(x))
	xn.w0 = w0
	xn.wPos = wPos
	cur := x
	for cur != 0 {
		f.pullET(cur)
		p := f.etNodes.at(int(cur)).parent
		if p == 0 {
			return cur
		}
		cur = p
	}
	return 0
}

func (f *focusOrderIndex) writeBackRoot(v *View, idHint NodeID, oldRoot, newRoot uint32) {
	if oldRoot == f.mainRoot {
		f.mainRoot = newRoot
		return
	}
	for cur := idHint; cur != 0 && int(cur) < v.nodeLen(); cur = v.hdr(cur).Parent {
		if m := f.metaIf(cur); m != nil && m.detachedRoot == oldRoot {
			m.detachedRoot = newRoot
			return
		}
	}
}

func (f *focusOrderIndex) freeETSubtree(etSub uint32, wasInMain bool) {
	if etSub == 0 {
		return
	}
	base := len(f.walkStack)
	f.walkStack = append(f.walkStack, etSub)
	for len(f.walkStack) > base {
		x := f.walkStack[len(f.walkStack)-1]
		f.walkStack = f.walkStack[:len(f.walkStack)-1]
		xn := f.etNodes.at(int(x))
		if xn.left != 0 {
			f.walkStack = append(f.walkStack, xn.left)
		}
		if xn.right != 0 {
			f.walkStack = append(f.walkStack, xn.right)
		}
		if xn.isExit == 0 && xn.nodeID != 0 {
			if m := f.metaIf(xn.nodeID); m != nil {
				if wasInMain && xn.wPos != 0 && m.posIdx != 0 {
					f.posRemove(m.posIdx)
				}
				m.enterTok = 0
				m.exitTok = 0
				m.posIdx = 0
				m.tabIndex = 0
				m.flags &^= (focusMetaInTree | focusMetaSelfFocus | focusMetaHidden | focusMetaDirtyNode | focusMetaDirtyStruct | focusMetaReordered)
			}
		}
		f.freeETNode(x)
	}
}

func (f *focusOrderIndex) allocPos(id NodeID, tabIndex int32) uint32 {
	var x uint32
	if n := len(f.freePos); n > 0 {
		x = f.freePos[n-1]
		f.freePos = f.freePos[:n-1]
	} else {
		x = uint32(f.posNodes.appendZeroed())
	}
	*f.posNodes.at(int(x)) = posNode{
		prio:     f.nextPrio(),
		nodeID:   id,
		tabIndex: tabIndex,
		size:     1,
	}
	return x
}

func (f *focusOrderIndex) freePosNode(x uint32) {
	*f.posNodes.at(int(x)) = posNode{}
	f.freePos = append(f.freePos, x)
}

func (f *focusOrderIndex) pullPos(x uint32) {
	n := f.posNodes.at(int(x))
	l := f.posNodes.at(int(n.left))
	r := f.posNodes.at(int(n.right))
	n.size = l.size + r.size + 1
	if n.left != 0 {
		l.parent = x
	}
	if n.right != 0 {
		r.parent = x
	}
}

func (f *focusOrderIndex) posRotateRight(y uint32) uint32 {
	yn := f.posNodes.at(int(y))
	x := yn.left
	xn := f.posNodes.at(int(x))
	yn.left = xn.right
	xn.right = y
	f.pullPos(y)
	f.pullPos(x)
	return x
}

func (f *focusOrderIndex) posRotateLeft(x uint32) uint32 {
	xn := f.posNodes.at(int(x))
	y := xn.right
	yn := f.posNodes.at(int(y))
	xn.right = yn.left
	yn.left = x
	f.pullPos(x)
	f.pullPos(y)
	return y
}

func (f *focusOrderIndex) posInsertAt(t, x uint32, myPos int) uint32 {
	if t == 0 {
		return x
	}
	tn := f.posNodes.at(int(t))
	xn := f.posNodes.at(int(x))
	var goLeft bool
	if xn.tabIndex != tn.tabIndex {
		goLeft = xn.tabIndex < tn.tabIndex
	} else {
		_, tPos := f.etRootAndPos(f.meta(tn.nodeID).enterTok)
		goLeft = myPos < tPos
	}
	if goLeft {
		tn.left = f.posInsertAt(tn.left, x, myPos)
		if f.posNodes.at(int(tn.left)).prio > tn.prio {
			return f.posRotateRight(t)
		}
		f.pullPos(t)
		return t
	}
	tn.right = f.posInsertAt(tn.right, x, myPos)
	if f.posNodes.at(int(tn.right)).prio > tn.prio {
		return f.posRotateLeft(t)
	}
	f.pullPos(t)
	return t
}

func (f *focusOrderIndex) posInsert(id NodeID, tabIndex int32) {
	m := f.meta(id)
	if m.posIdx != 0 {
		return
	}
	_, myPos := f.etRootAndPos(m.enterTok)
	x := f.allocPos(id, tabIndex)
	m.posIdx = x
	f.posRoot = f.posInsertAt(f.posRoot, x, myPos)
	if f.posRoot != 0 {
		f.posNodes.at(int(f.posRoot)).parent = 0
	}
	f.posEpoch++
}

func (f *focusOrderIndex) posSplit(t uint32, k int) (uint32, uint32) {
	if t == 0 {
		return 0, 0
	}
	if k <= 0 {
		f.posNodes.at(int(t)).parent = 0
		return 0, t
	}
	tn := f.posNodes.at(int(t))
	if k >= int(tn.size) {
		tn.parent = 0
		return t, 0
	}
	lSize := int(f.posNodes.at(int(tn.left)).size)
	if k <= lSize {
		ll, lr := f.posSplit(tn.left, k)
		tn.left = lr
		f.pullPos(t)
		tn.parent = 0
		return ll, t
	}
	rl, rr := f.posSplit(tn.right, k-lSize-1)
	tn.right = rl
	f.pullPos(t)
	tn.parent = 0
	return t, rr
}

func (f *focusOrderIndex) posJoin(l, r uint32) uint32 {
	if l == 0 {
		if r != 0 {
			f.posNodes.at(int(r)).parent = 0
		}
		return r
	}
	if r == 0 {
		f.posNodes.at(int(l)).parent = 0
		return l
	}
	ln := f.posNodes.at(int(l))
	rn := f.posNodes.at(int(r))
	var res uint32
	if ln.prio >= rn.prio {
		ln.right = f.posJoin(ln.right, r)
		f.pullPos(l)
		res = l
	} else {
		rn.left = f.posJoin(l, rn.left)
		f.pullPos(r)
		res = r
	}
	f.posNodes.at(int(res)).parent = 0
	return res
}

func (f *focusOrderIndex) posRank(x uint32) int {
	cur := x
	xn := f.posNodes.at(int(cur))
	pos := int(f.posNodes.at(int(xn.left)).size)
	for p := xn.parent; p != 0; {
		pn := f.posNodes.at(int(p))
		if cur == pn.right {
			pos += int(f.posNodes.at(int(pn.left)).size) + 1
		}
		cur = p
		p = pn.parent
	}
	return pos
}

func (f *focusOrderIndex) posSelect(k int) NodeID {
	cur := f.posRoot
	for cur != 0 {
		n := f.posNodes.at(int(cur))
		lSize := int(f.posNodes.at(int(n.left)).size)
		if k < lSize {
			cur = n.left
		} else if k == lSize {
			return n.nodeID
		} else {
			k -= lSize + 1
			cur = n.right
		}
	}
	return 0
}

func (f *focusOrderIndex) posRemove(x uint32) {
	if x == 0 {
		return
	}
	r := f.posRank(x)
	l, rest := f.posSplit(f.posRoot, r)
	_, rr := f.posSplit(rest, 1)
	f.posRoot = f.posJoin(l, rr)
	f.freePosNode(x)
	f.posEpoch++
}

func (f *focusOrderIndex) collectPosNodes(etSub uint32) {
	f.posScratch = f.posScratch[:0]
	if etSub == 0 || f.etNodes.at(int(etSub)).sumPos == 0 {
		return
	}
	base := len(f.walkStack)
	f.walkStack = append(f.walkStack, etSub)
	for len(f.walkStack) > base {
		x := f.walkStack[len(f.walkStack)-1]
		f.walkStack = f.walkStack[:len(f.walkStack)-1]
		xn := f.etNodes.at(int(x))
		if xn.sumPos == 0 {
			continue
		}
		if xn.wPos != 0 {
			f.posScratch = append(f.posScratch, xn.nodeID)
		}
		if xn.right != 0 && f.etNodes.at(int(xn.right)).sumPos > 0 {
			f.walkStack = append(f.walkStack, xn.right)
		}
		if xn.left != 0 && f.etNodes.at(int(xn.left)).sumPos > 0 {
			f.walkStack = append(f.walkStack, xn.left)
		}
	}
}

func (f *focusOrderIndex) removePosInET(etSub uint32) {
	f.collectPosNodes(etSub)
	for _, nid := range f.posScratch {
		if m := f.metaIf(nid); m != nil && m.posIdx != 0 {
			f.posRemove(m.posIdx)
			m.posIdx = 0
		}
	}
}

func (f *focusOrderIndex) addPosInET(etSub uint32) {
	f.collectPosNodes(etSub)
	for _, nid := range f.posScratch {
		if m := f.metaIf(nid); m != nil && m.posIdx == 0 && m.flags&focusMetaSelfFocus != 0 && m.tabIndex > 0 {
			f.posInsert(nid, m.tabIndex)
		}
	}
}

func (v *View) computeSelfFocus(id NodeID) (bool, int) {
	hdr := v.hdr(id)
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
			return true, ti
		}
	}
	return false, 0
}

func (f *focusOrderIndex) pushSpineET(spineBase int, x uint32) {
	xp := f.etNodes.at(int(x)).prio
	var last uint32
	for len(f.spine) > spineBase {
		top := f.spine[len(f.spine)-1]
		if f.etNodes.at(int(top)).prio >= xp {
			break
		}
		f.spine = f.spine[:len(f.spine)-1]
		f.etNodes.at(int(top)).right = last
		if last != 0 {
			f.etNodes.at(int(last)).parent = top
		}
		f.pullET(top)
		last = top
	}
	f.etNodes.at(int(x)).left = last
	if last != 0 {
		f.etNodes.at(int(last)).parent = x
	}
	f.pullET(x)
	f.spine = append(f.spine, x)
}

func (f *focusOrderIndex) enterBuildNode(v *View, u NodeID, spineBase int, trackPos bool) focusBuildFrame {
	selfFocus, ti := v.computeSelfFocus(u)
	var w0, wPos uint8
	var flags uint8 = focusMetaInTree
	if selfFocus {
		flags |= focusMetaSelfFocus
		if ti == 0 {
			w0 = 1
		} else {
			wPos = 1
		}
	}
	enterTok := f.allocET(u, w0, wPos, 0)
	exitTok := f.allocET(u, 0, 0, 1)
	m := f.ensureMeta(u)
	m.enterTok = enterTok
	m.exitTok = exitTok
	m.detachedRoot = 0
	m.posIdx = 0
	m.tabIndex = int32(ti)
	m.flags = flags
	if trackPos && wPos != 0 {
		f.posScratch = append(f.posScratch, u)
	}
	f.pushSpineET(spineBase, enterTok)
	return focusBuildFrame{
		id:        u,
		nextChild: v.hdr(u).FirstChild,
		exitTok:   exitTok,
	}
}

func (f *focusOrderIndex) buildVisibleSubtree(v *View, root NodeID, trackPos bool) uint32 {
	stackBase := len(f.buildStack)
	spineBase := len(f.spine)
	f.buildStack = append(f.buildStack, f.enterBuildNode(v, root, spineBase, trackPos))
	for len(f.buildStack) > stackBase {
		fr := &f.buildStack[len(f.buildStack)-1]
		ch := fr.nextChild
		for ch != 0 && !v.hdr(ch).isAlive() {
			ch = v.hdr(ch).NextSibling
		}
		if ch == 0 {
			exitTok := fr.exitTok
			f.buildStack = f.buildStack[:len(f.buildStack)-1]
			f.pushSpineET(spineBase, exitTok)
			continue
		}
		fr.nextChild = v.hdr(ch).NextSibling
		if v.hdr(ch).Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
			sub := f.buildVisibleSubtree(v, ch, false)
			m := f.ensureMeta(ch)
			m.detachedRoot = sub
			m.flags |= focusMetaHidden
		} else {
			f.buildStack = append(f.buildStack, f.enterBuildNode(v, ch, spineBase, trackPos))
		}
	}
	var last uint32
	for len(f.spine) > spineBase {
		top := f.spine[len(f.spine)-1]
		f.spine = f.spine[:len(f.spine)-1]
		f.etNodes.at(int(top)).right = last
		if last != 0 {
			f.etNodes.at(int(last)).parent = top
		}
		f.pullET(top)
		last = top
	}
	if last != 0 {
		f.etNodes.at(int(last)).parent = 0
	}
	return last
}

func (f *focusOrderIndex) buildSubtree(v *View, root NodeID, globallyVisible bool) uint32 {
	if root == 0 || int(root) >= v.nodeLen() || !v.hdr(root).isAlive() {
		return 0
	}
	if v.hdr(root).Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0 {
		sub := f.buildVisibleSubtree(v, root, false)
		m := f.ensureMeta(root)
		m.detachedRoot = sub
		m.flags |= focusMetaHidden
		return 0
	}
	if !globallyVisible {
		return f.buildVisibleSubtree(v, root, false)
	}
	f.posScratch = f.posScratch[:0]
	sub := f.buildVisibleSubtree(v, root, true)
	return sub
}

func (f *focusOrderIndex) flushBuildPosScratch() {
	for _, nid := range f.posScratch {
		if m := f.metaIf(nid); m != nil && m.posIdx == 0 && m.flags&focusMetaSelfFocus != 0 && m.tabIndex > 0 {
			f.posInsert(nid, m.tabIndex)
		}
	}
	f.posScratch = f.posScratch[:0]
}

func (f *focusOrderIndex) syncNode(v *View, id NodeID) {
	m := f.meta(id)
	wasHidden := m.flags&focusMetaHidden != 0
	nowHidden := v.hdr(id).Flags&(nodeFlagHidden|nodeFlagCollapsed) != 0
	nowFocus, nowTI := v.computeSelfFocus(id)
	wasFocus := m.flags&focusMetaSelfFocus != 0
	wasTI := int(m.tabIndex)

	var newW0, newWPos uint8
	if nowFocus {
		if nowTI == 0 {
			newW0 = 1
		} else {
			newWPos = 1
		}
	}

	if wasHidden && nowHidden {
		if nowFocus != wasFocus || (nowFocus && nowTI != wasTI) {
			f.etUpdateWeight(m.enterTok, newW0, newWPos)
			if nowFocus {
				m.flags |= focusMetaSelfFocus
				m.tabIndex = int32(nowTI)
			} else {
				m.flags &^= focusMetaSelfFocus
				m.tabIndex = 0
			}
		}
		return
	}

	if !wasHidden && nowHidden {
		root, posL := f.etRootAndPos(m.enterTok)
		_, posR := f.etRootAndPos(m.exitTok)
		globallyVisible := root == f.mainRoot
		a, bc := f.etSplit(root, posL)
		b, c := f.etSplit(bc, posR-posL+1)
		newRoot := f.etJoin(a, c)
		f.writeBackRoot(v, v.hdr(id).Parent, root, newRoot)
		m.detachedRoot = b
		m.flags |= focusMetaHidden
		f.etEpoch++
		if globallyVisible && f.etNodes.at(int(b)).sumPos > 0 {
			f.removePosInET(b)
		}
		if nowFocus != wasFocus || (nowFocus && nowTI != wasTI) {
			b = f.etUpdateWeight(m.enterTok, newW0, newWPos)
			m.detachedRoot = b
			if nowFocus {
				m.flags |= focusMetaSelfFocus
				m.tabIndex = int32(nowTI)
			} else {
				m.flags &^= focusMetaSelfFocus
				m.tabIndex = 0
			}
		}
		return
	}

	if wasHidden && !nowHidden {
		b := m.detachedRoot
		m.detachedRoot = 0
		m.flags &^= focusMetaHidden
		if nowFocus != wasFocus || (nowFocus && nowTI != wasTI) {
			b = f.etUpdateWeight(m.enterTok, newW0, newWPos)
			if nowFocus {
				m.flags |= focusMetaSelfFocus
				m.tabIndex = int32(nowTI)
			} else {
				m.flags &^= focusMetaSelfFocus
				m.tabIndex = 0
			}
		}
		var globallyVisible bool
		if id == v.rootNode {
			f.mainRoot = b
			globallyVisible = true
		} else {
			p := v.hdr(id).Parent
			pm := f.meta(p)
			parentRoot, _ := f.etRootAndPos(pm.enterTok)
			globallyVisible = parentRoot == f.mainRoot
			insPos := 0
			var nextVis NodeID
			for sib := v.hdr(id).NextSibling; sib != 0; sib = v.hdr(sib).NextSibling {
				if sm := f.metaIf(sib); sm != nil && sm.flags&focusMetaInTree != 0 && sm.detachedRoot == 0 {
					nextVis = sib
					break
				}
			}
			if nextVis != 0 {
				_, insPos = f.etRootAndPos(f.meta(nextVis).enterTok)
			} else {
				_, insPos = f.etRootAndPos(pm.exitTok)
			}
			l, r := f.etSplit(parentRoot, insPos)
			newParentRoot := f.etJoin(f.etJoin(l, b), r)
			f.writeBackRoot(v, p, parentRoot, newParentRoot)
		}
		f.etEpoch++
		if globallyVisible && f.etNodes.at(int(b)).sumPos > 0 {
			f.addPosInET(b)
		}
		return
	}

	// !wasHidden && !nowHidden
	if nowFocus == wasFocus && (!nowFocus || nowTI == wasTI) {
		return
	}
	root := f.etUpdateWeight(m.enterTok, newW0, newWPos)
	globallyVisible := root == f.mainRoot
	if globallyVisible {
		if wasFocus && wasTI > 0 && (!nowFocus || nowTI != wasTI) && m.posIdx != 0 {
			f.posRemove(m.posIdx)
			m.posIdx = 0
		}
		if nowFocus && nowTI > 0 && m.posIdx == 0 {
			f.posInsert(id, int32(nowTI))
		}
	}
	if nowFocus {
		m.flags |= focusMetaSelfFocus
		m.tabIndex = int32(nowTI)
	} else {
		m.flags &^= focusMetaSelfFocus
		m.tabIndex = 0
	}
}

func (f *focusOrderIndex) syncParent(v *View, p NodeID, reordered bool) {
	pm := f.meta(p)
	if !reordered {
		root, _ := f.etRootAndPos(pm.enterTok)
		globallyVisible := root == f.mainRoot
		var prevVis NodeID
		for ch := v.hdr(p).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
			cm := f.ensureMeta(ch)
			if cm.flags&focusMetaInTree == 0 {
				sub := f.buildSubtree(v, ch, globallyVisible)
				if sub != 0 {
					var insPos int
					if prevVis != 0 {
						_, insPos = f.etRootAndPos(f.meta(prevVis).exitTok)
						insPos++
					} else {
						_, insPos = f.etRootAndPos(pm.enterTok)
						insPos++
					}
					l, r := f.etSplit(root, insPos)
					newRoot := f.etJoin(f.etJoin(l, sub), r)
					f.writeBackRoot(v, p, root, newRoot)
					root = newRoot
					f.etEpoch++
					if globallyVisible && len(f.posScratch) > 0 {
						f.flushBuildPosScratch()
					}
					prevVis = ch
				}
			} else if cm.detachedRoot == 0 {
				prevVis = ch
			}
		}
		return
	}

	root, posEnter := f.etRootAndPos(pm.enterTok)
	_, posExit := f.etRootAndPos(pm.exitTok)
	globallyVisible := root == f.mainRoot
	l, mr := f.etSplit(root, posEnter+1)
	mid, r := f.etSplit(mr, posExit-posEnter-1)
	if globallyVisible && mid != 0 && f.etNodes.at(int(mid)).sumPos > 0 {
		f.removePosInET(mid)
	}
	var newMid uint32
	for ch := v.hdr(p).FirstChild; ch != 0; ch = v.hdr(ch).NextSibling {
		cm := f.ensureMeta(ch)
		if cm.flags&focusMetaInTree == 0 {
			sub := f.buildSubtree(v, ch, false)
			if sub != 0 {
				newMid = f.etJoin(newMid, sub)
			}
		} else if cm.detachedRoot == 0 {
			_, p1 := f.etRootAndPos(cm.enterTok)
			_, p2 := f.etRootAndPos(cm.exitTok)
			a, bc := f.etSplit(mid, p1)
			sub, c := f.etSplit(bc, p2-p1+1)
			mid = f.etJoin(a, c)
			newMid = f.etJoin(newMid, sub)
		}
	}
	if mid != 0 {
		f.freeETSubtree(mid, false)
	}
	newRoot := f.etJoin(f.etJoin(l, newMid), r)
	f.writeBackRoot(v, p, root, newRoot)
	f.etEpoch++
	if globallyVisible && newMid != 0 && f.etNodes.at(int(newMid)).sumPos > 0 {
		f.addPosInET(newMid)
	}
}

func (f *focusOrderIndex) sync(v *View) {
	if v == nil || v.rootNode == 0 || !v.nodeAlive(v.rootNode) {
		if f.initialized {
			f.reset()
		}
		return
	}
	if f.initialized && f.rootNode != v.rootNode {
		f.reset()
	}
	if !f.initialized {
		f.ensureSentinels()
		f.rootNode = v.rootNode
		f.initialized = true
		f.dirtyNodes = f.dirtyNodes[:0]
		f.dirtyParents = f.dirtyParents[:0]
		f.mainRoot = f.buildSubtree(v, v.rootNode, true)
		f.etEpoch++
		if f.mainRoot != 0 && len(f.posScratch) > 0 {
			f.flushBuildPosScratch()
		}
		return
	}
	for i := 0; i < len(f.dirtyNodes); i++ {
		id := f.dirtyNodes[i]
		if !v.nodeAlive(id) {
			continue
		}
		m := f.metaIf(id)
		if m == nil || m.flags&focusMetaDirtyNode == 0 {
			continue
		}
		m.flags &^= focusMetaDirtyNode
		if m.flags&focusMetaInTree == 0 {
			continue
		}
		f.syncNode(v, id)
	}
	f.dirtyNodes = f.dirtyNodes[:0]

	for i := 0; i < len(f.dirtyParents); i++ {
		id := f.dirtyParents[i]
		if !v.nodeAlive(id) {
			continue
		}
		m := f.metaIf(id)
		if m == nil || m.flags&focusMetaDirtyStruct == 0 {
			continue
		}
		reordered := m.flags&focusMetaReordered != 0
		m.flags &^= (focusMetaDirtyStruct | focusMetaReordered)
		if m.flags&focusMetaInTree == 0 {
			continue
		}
		f.syncParent(v, id, reordered)
	}
	f.dirtyParents = f.dirtyParents[:0]
}

func (f *focusOrderIndex) collectTrapPosRec(x uint32, base, lo, hi int) {
	if x == 0 {
		return
	}
	xn := f.etNodes.at(int(x))
	if xn.sumPos == 0 {
		return
	}
	end := base + int(xn.size)
	if end <= lo || base > hi {
		return
	}
	lSize := int(f.etNodes.at(int(xn.left)).size)
	mid := base + lSize
	if xn.left != 0 && mid > lo {
		f.collectTrapPosRec(xn.left, base, lo, hi)
	}
	if xn.wPos != 0 && mid >= lo && mid <= hi {
		f.trapPosScratch = append(f.trapPosScratch, trapPosCand{
			id:       xn.nodeID,
			tabIndex: f.meta(xn.nodeID).tabIndex,
			etPos:    uint32(mid),
		})
	}
	if xn.right != 0 && mid+1 <= hi {
		f.collectTrapPosRec(xn.right, mid+1, lo, hi)
	}
}

func (f *focusOrderIndex) ensureTrapPosCache(trapRoot NodeID, posEnterTrap, posExitTrap int) {
	if f.cachedTrapRoot == trapRoot && f.cachedETEpoch == f.etEpoch && f.cachedPosEpoch == f.posEpoch {
		return
	}
	f.trapPosScratch = f.trapPosScratch[:0]
	f.collectTrapPosRec(f.mainRoot, 0, posEnterTrap, posExitTrap)
	slices.SortFunc(f.trapPosScratch, func(a, b trapPosCand) int {
		if a.tabIndex != b.tabIndex {
			return cmp.Compare(a.tabIndex, b.tabIndex)
		}
		return cmp.Compare(a.etPos, b.etPos)
	})
	f.cachedTrapRoot = trapRoot
	f.cachedETEpoch = f.etEpoch
	f.cachedPosEpoch = f.posEpoch
}

func (f *focusOrderIndex) nextFocusNode(v *View, trapRoot, focused NodeID, reverse bool) NodeID {
	f.sync(v)
	if f.mainRoot == 0 || trapRoot == 0 || !v.nodeAlive(trapRoot) {
		return 0
	}
	tm := f.metaIf(trapRoot)
	if tm == nil || tm.flags&focusMetaInTree == 0 || tm.detachedRoot != 0 {
		return 0
	}
	rootStart, rStart0, rStartPos := f.etRanks(tm.enterTok)
	if rootStart != f.mainRoot {
		return 0
	}
	_, rEnd0, rEndPos := f.etRanks(tm.exitTok)
	count0 := rEnd0 - rStart0
	countPos := rEndPos - rStartPos
	total := countPos + count0
	if total == 0 {
		return 0
	}

	curIdx := -1
	if trapRoot == v.rootNode {
		if focused != 0 {
			if fm := f.metaIf(focused); fm != nil && fm.flags&focusMetaInTree != 0 && fm.flags&focusMetaSelfFocus != 0 && fm.detachedRoot == 0 {
				if fm.tabIndex > 0 && fm.posIdx != 0 {
					curIdx = f.posRank(fm.posIdx)
				} else if fm.tabIndex == 0 {
					rFocused, rank0, _ := f.etRanks(fm.enterTok)
					if rFocused == f.mainRoot {
						curIdx = countPos + (rank0 - rStart0)
					}
				}
			}
		}
		nextIdx := 0
		if reverse {
			nextIdx = total - 1
			if curIdx >= 0 {
				nextIdx = (curIdx - 1 + total) % total
			}
		} else if curIdx >= 0 {
			nextIdx = (curIdx + 1) % total
		}
		if nextIdx < countPos {
			return f.posSelect(nextIdx)
		}
		return f.etSelect0(f.mainRoot, rStart0+(nextIdx-countPos))
	}

	// Trapped/modal subtree.
	var posEnterTrap, posExitTrap int
	if countPos > 0 {
		_, posEnterTrap = f.etRootAndPos(tm.enterTok)
		_, posExitTrap = f.etRootAndPos(tm.exitTok)
		f.ensureTrapPosCache(trapRoot, posEnterTrap, posExitTrap)
	}
	if focused != 0 {
		if fm := f.metaIf(focused); fm != nil && fm.flags&focusMetaInTree != 0 && fm.flags&focusMetaSelfFocus != 0 && fm.detachedRoot == 0 {
			if fm.tabIndex > 0 && fm.posIdx != 0 && countPos > 0 {
				rFocused, posFocused := f.etRootAndPos(fm.enterTok)
				if rFocused == f.mainRoot && posFocused >= posEnterTrap && posFocused <= posExitTrap {
					idx, found := slices.BinarySearchFunc(f.trapPosScratch, trapPosCand{
						tabIndex: fm.tabIndex,
						etPos:    uint32(posFocused),
					}, func(a, b trapPosCand) int {
						if a.tabIndex != b.tabIndex {
							return cmp.Compare(a.tabIndex, b.tabIndex)
						}
						return cmp.Compare(a.etPos, b.etPos)
					})
					if found {
						curIdx = idx
					}
				}
			} else if fm.tabIndex == 0 {
				rFocused, rank0, _ := f.etRanks(fm.enterTok)
				if rFocused == f.mainRoot && rank0 >= rStart0 && rank0 < rEnd0 {
					curIdx = countPos + (rank0 - rStart0)
				}
			}
		}
	}
	nextIdx := 0
	if reverse {
		nextIdx = total - 1
		if curIdx >= 0 {
			nextIdx = (curIdx - 1 + total) % total
		}
	} else if curIdx >= 0 {
		nextIdx = (curIdx + 1) % total
	}
	if nextIdx < countPos {
		return f.trapPosScratch[nextIdx].id
	}
	return f.etSelect0(f.mainRoot, rStart0+(nextIdx-countPos))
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
