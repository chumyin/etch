package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
)

// Access configures accessibility semantics for a UI node.
// Only materialized into rt/engine.AccessSync when Surface.AccessibilityOn() is true.
type Access struct {
	Role            geom.AccessRole
	Label           string
	Value           string
	Placeholder     string
	Description     string
	TestID          string
	KeyShortcuts    string
	RoleDescription string
	States          geom.AccessStates
	Actions         geom.AccessActions
	Min             float64
	Max             float64
	Now             float64
	Step            float64
	SelStart        int
	SelEnd          int
	Level           int
	PosInSet        int
	SetSize         int
	RowCount        int
	ColCount        int
	RowIndex        int
	ColIndex        int
	RowSpan         int
	ColSpan         int
	Current         geom.AccessCurrent
	AutoComplete    geom.AccessAutoComplete
	HasPopup        geom.AccessPopup
	Controls        []NodeKey
	DescribedBy     []NodeKey
	ErrorMessage    []NodeKey
	OnAction        func(kind geom.AccessActionKind, ev geom.SurfaceEvent) bool
}

// AccessProvider lazily supplies virtual accessibility children for virtualized
// containers (e.g. a 10,000-row list backed by < 40 live UI nodes) only when AT is active.
type AccessProvider interface {
	AccessChildCount() int
	AccessChild(index int) geom.AccessNode
	AccessAction(index int, action geom.AccessActionKind, ev geom.SurfaceEvent) bool
}

type nodeAccess struct {
	node        NodeID
	access      Access
	hasAccess   bool
	provider    AccessProvider
	hasProvider bool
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
	na.access = a
	na.hasAccess = true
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
	v.surf.MarkDirty(geom.DirtyAccess)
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
	v.surf.MarkDirty(geom.DirtyAccess)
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

func (v *View) resolveAccessKeys(keys []NodeKey, dst []uint64) []uint64 {
	if len(keys) == 0 || len(v.keyToNode) == 0 {
		return nil
	}
	out := dst[:0]
	for _, k := range keys {
		if k == 0 {
			continue
		}
		if nid := v.keyToNode[k]; nid != 0 && int(nid) < len(v.nodes) && v.nodes[nid].isAlive() {
			out = append(out, uint64(nid))
		}
	}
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

	if v.rootNode != 0 && int(v.rootNode) < len(v.nodes) && v.nodes[v.rootNode].isAlive() {
		v.appendAccessSubtree(v.rootNode, 0, 0, gen)
	}
	syncer.SetChildOrder(0, v.accessOrderBuf[0])

	for id, seenGen := range v.accessLiveGen {
		if seenGen != gen {
			syncer.Remove(id)
			delete(v.accessLiveGen, id)
		}
	}

	focusAX := uint64(0)
	for cur := v.focusedNode; cur != 0 && int(cur) < len(v.nodes) && v.nodes[cur].isAlive(); cur = v.nodes[cur].parent {
		if v.accessLiveGen[uint64(cur)] == gen {
			focusAX = uint64(cur)
			break
		}
	}
	syncer.SetFocus(focusAX)
	syncer.Flush(s)
}

func (v *View) appendAccessSubtree(id NodeID, parentAXID uint64, depth int, gen uint32) {
	n := &v.nodes[id]
	if !n.isAlive() || n.isCollapsed() || n.isHidden() {
		return
	}
	in := v.nodeInteractIf(id)
	var na *nodeAccess
	if in != nil && in.accessIdx != 0 && int(in.accessIdx) < len(v.accessNodes) {
		na = &v.accessNodes[in.accessIdx]
	}

	var textLabel string
	hasText := false
	if n.coldText != 0 && int(n.coldText) < len(v.coldTexts) {
		ct := &v.coldTexts[n.coldText]
		textLabel = ct.str
		if ct.st != nil {
			textLabel = ct.st.Peek()
		}
		hasText = textLabel != ""
	}

	hasExplicit := na != nil && na.hasAccess
	hasProvider := na != nil && na.hasProvider && na.provider != nil
	hasFocusable := in != nil && in.focusable
	emit := hasExplicit || hasProvider || hasFocusable || hasText

	if emit {
		wx, wy := v.nodeWorldOrigin(id)
		var an geom.AccessNode
		if hasExplicit {
			a := &na.access
			an = geom.AccessNode{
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
			v.accessControlsBuf = v.resolveAccessKeys(a.Controls, v.accessControlsBuf)
			v.accessDescribedBuf = v.resolveAccessKeys(a.DescribedBy, v.accessDescribedBuf)
			v.accessErrMsgBuf = v.resolveAccessKeys(a.ErrorMessage, v.accessErrMsgBuf)
			an.Controls = v.accessControlsBuf
			an.DescribedBy = v.accessDescribedBuf
			an.ErrorMessage = v.accessErrMsgBuf
		}
		if hasText && !hasExplicit {
			an.Role = geom.RoleText
			an.Label = textLabel
		} else if hasText && an.Label == "" {
			an.Label = textLabel
		}
		if in != nil {
			if in.focusable {
				if in.focus.Disabled {
					an.States |= geom.AccessDisabled
				} else {
					an.States |= geom.AccessFocusable
					an.Actions |= geom.ActionFocus
				}
			}
			if in.onClick != nil || in.input.OnClick != nil {
				an.Actions |= geom.ActionPress
				if !hasExplicit && an.Role == geom.RoleGroup {
					an.Role = geom.RoleButton
				}
			}
		}
		an.ID = uint64(id)
		an.ParentID = parentAXID
		an.Bounds = geom.RectF{
			X: float64(wx),
			Y: float64(wy),
			W: float64(n.rect[2]),
			H: float64(n.rect[3]),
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
				cn.Bounds.X += float64(wx)
				cn.Bounds.Y += float64(wy)
				v.accessSync.Upsert(cn)
				v.accessLiveGen[cn.ID] = gen
				v.accessOrderBuf[nextDepth] = append(v.accessOrderBuf[nextDepth], cn.ID)
			}
		}

		for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
			v.appendAccessSubtree(ch, uint64(id), nextDepth, gen)
		}
		v.accessSync.SetChildOrder(uint64(id), v.accessOrderBuf[nextDepth])
		return
	}

	for ch := n.firstChild; ch != 0; ch = v.nodes[ch].nextSibling {
		v.appendAccessSubtree(ch, parentAXID, depth, gen)
	}
}

func (v *View) handleAccessAction(ev geom.SurfaceEvent) bool {
	if hostID, idx, isVirt := decodeVirtualAccessID(ev.ID); isVirt {
		if int(hostID) >= len(v.nodes) || !v.nodes[hostID].isAlive() || !v.isNodeVisibleInTree(hostID) {
			return false
		}
		na := v.nodeAccessIf(hostID)
		if na == nil || !na.hasProvider || na.provider == nil {
			return false
		}
		return na.provider.AccessAction(idx, ev.Action, ev)
	}

	id := NodeID(ev.ID)
	if id == 0 || int(id) >= len(v.nodes) || !v.nodes[id].isAlive() || !v.isNodeVisibleInTree(id) {
		return false
	}
	if na := v.nodeAccessIf(id); na != nil && na.hasAccess && na.access.OnAction != nil {
		if na.access.OnAction(ev.Action, ev) {
			return true
		}
	}
	switch ev.Action {
	case geom.AccessFocus:
		return v.setFocusedNode(id, FocusOpts{Quiet: false, PreventScroll: false}, true)
	case geom.AccessScrollIntoView:
		v.execScrollIntoViewID(id, ScrollIntoOpts{Margin: PadAll(8)})
		return true
	case geom.AccessPress:
		handled, _ := v.dispatchInputPath(id, ev, func(in *nodeInteract, ie *InputEvent) {
			if in.onClick != nil {
				in.onClick(ie)
			}
			if in.input.OnClick != nil {
				in.input.OnClick(ie)
			}
		})
		return handled
	}
	return false
}
