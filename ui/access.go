package ui

import (
	"cmp"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/sys/input"
)

type Access struct {
	Role                                                     input.AccessRole
	Label, Value, Placeholder, Description, TestID           string
	KeyShortcuts, RoleDescription                            string
	States                                                   input.AccessStates
	Actions                                                  input.AccessActions
	Min, Max, Now, Step                                      float64
	SelStart, SelEnd, Level, PosInSet, SetSize               int
	RowCount, ColCount, RowIndex, ColIndex, RowSpan, ColSpan int
	TextRuns                                                 []input.AccessTextRun
	LineBoxes                                                []input.AccessLineBox
	Current                                                  input.AccessCurrent
	AutoComplete                                             input.AccessAutoComplete
	HasPopup                                                 input.AccessPopup
	Controls, DescribedBy, ErrorMessage                      []*Ref
	OnAction                                                 func(kind input.AccessActionKind, ev input.AccessActionEvent) bool
}

// AccessChild describes one virtual accessibility child supplied by an AccessProvider.
type AccessChild struct {
	Access Access
	Bounds geom.RectF
}

// AccessProvider supplies virtual accessibility children for custom widgets
// (such as editors or virtualized grids). Optional capabilities (like
// AccessFocusedProvider) are queried via side-interfaces so AccessProvider's
// core method set remains stable across 1.x.
type AccessProvider interface {
	AccessChildCount() int
	AccessChild(index int) AccessChild
	AccessAction(index int, action input.AccessActionKind, ev input.AccessActionEvent) bool
}

// AccessFocusedProvider is an optional side-interface implemented alongside
// AccessProvider to report which virtual child currently holds logical focus.
type AccessFocusedProvider interface{ AccessFocusedChild() (index int, ok bool) }

func virtualAccessID(hostID NodeID, index int) uint64 {
	return (uint64(hostID) << 32) | uint64(uint32(index)+1)
}
func decodeVirtualAccessID(id uint64) (NodeID, int, bool) {
	if id>>32 == 0 || uint32(id) == 0 {
		return 0, 0, false
	}
	return NodeID(id >> 32), int(uint32(id) - 1), true
}

func (c *Ctx) Announce(msg string)  { c.v.Announce(msg) }
func (v *View) Announce(msg string) { v.sendAccessNotice(msg, false) }
func (c *Ctx) Alert(msg string)     { c.v.Alert(msg) }
func (v *View) Alert(msg string)    { v.sendAccessNotice(msg, true) }

func (v *View) sendAccessNotice(msg string, alert bool) {
	if v == nil || v.detached.Load() || v.surf == nil || !v.surf.AccessibilityOn() || msg == "" {
		return
	}
	if alert {
		v.surf.Alert(msg)
	} else {
		v.surf.Announce(msg)
	}
	v.surf.RequestWake()
}

func (v *View) resolveAccessRefs(refs, extra []*Ref) []uint64 {
	var out []uint64
	for _, group := range [2][]*Ref{refs, extra} {
		for _, r := range group {
			if r != nil && r.v.Load() == v {
				if nid := r.nodeID(); nid != 0 && v.isNodeVisibleInTree(nid) && !slices.Contains(out, uint64(nid)) {
					out = append(out, uint64(nid))
				}
			}
		}
	}
	return out
}

func (v *View) buildAccessNode(id NodeID, local, bounds geom.RectF, emitVirtual bool) (osinput.AccessNode, bool) {
	if v == nil || v.surf == nil || !v.surf.AccessibilityOn() || !v.nodeAlive(id) || !v.isNodeVisibleInTree(id) {
		return osinput.AccessNode{}, false
	}
	a, hasAccess := v.accesses[id]
	prov, hasProv := v.accessProviders[id]
	rel, hasRel := v.accessRels[id]
	testID, in := v.testIDs[id], v.nodeInteractIf(id)
	_, hasTI := v.textInputs[id]
	focusable := v.isNodeFocusable(id)
	hasClick := in != nil && (in.onClick != nil || (in.hasInput && in.input.OnClick != nil))
	var textLabel string
	if v.hdr(id).Kind == nodeText {
		textLabel = textStringOf(v, id)
	}
	if !hasAccess && !(hasProv && prov != nil) && !focusable && !hasClick && !hasTI && textLabel == "" && testID == "" && !hasRel {
		return osinput.AccessNode{}, false
	}
	var parentAX NodeID
	for p := v.hdr(id).Parent; p != 0 && v.nodeAlive(p); p = v.hdr(p).Parent {
		if v.hdr(p).Flags&nodeFlagAccess != 0 {
			parentAX = p
			break
		}
	}
	an := osinput.AccessNode{ID: uint64(id), ParentID: uint64(parentAX), Parent: -1, Bounds: bounds}
	if hasAccess {
		an.Role, an.Label, an.Value, an.Placeholder = a.Role, a.Label, a.Value, a.Placeholder
		an.Description, an.TestID, an.KeyShortcuts, an.RoleDescription = a.Description, a.TestID, a.KeyShortcuts, a.RoleDescription
		an.States, an.Actions, an.Min, an.Max, an.Now, an.Step = a.States, a.Actions, a.Min, a.Max, a.Now, a.Step
		an.SelStart, an.SelEnd, an.TextRuns, an.LineBoxes = a.SelStart, a.SelEnd, a.TextRuns, a.LineBoxes
		an.Level, an.PosInSet, an.SetSize = a.Level, a.PosInSet, a.SetSize
		an.RowCount, an.ColCount, an.RowIndex, an.ColIndex, an.RowSpan, an.ColSpan = a.RowCount, a.ColCount, a.RowIndex, a.ColIndex, a.RowSpan, a.ColSpan
		an.Current, an.AutoComplete, an.HasPopup = a.Current, a.AutoComplete, a.HasPopup
	}
	if hasAccess || hasRel {
		an.Controls, an.DescribedBy, an.ErrorMessage = v.resolveAccessRefs(a.Controls, rel.controls), v.resolveAccessRefs(a.DescribedBy, rel.describedBy), v.resolveAccessRefs(a.ErrorMessage, rel.errorMessage)
	}
	if hasRel && rel.invalid {
		an.States |= input.AccessInvalid
	}
	an.TestID = cmp.Or(an.TestID, testID)
	if an.Label == "" && textLabel != "" {
		an.Label = textLabel
		if an.Role == 0 {
			an.Role = input.RoleText
		}
	}
	if !hasAccess && an.Role == 0 {
		switch {
		case hasTI:
			an.Role = input.RoleTextField
		case hasClick:
			an.Role = input.RoleButton
		default:
			an.Role = input.RoleGroup
		}
	}
	if v.isNodeDisabled(id) {
		an.States |= input.AccessDisabled
	}
	if focusable {
		an.States, an.Actions = an.States|input.AccessFocusable, an.Actions|input.ActionFocus
	}
	if hasClick && !v.isNodeDisabled(id) {
		an.Actions |= input.ActionPress
	}
	if emitVirtual && hasProv && prov != nil && v.enc != nil {
		for i, cnt := 0, prov.AccessChildCount(); i < cnt; i++ {
			ch := prov.AccessChild(i)
			ca := ch.Access
			localCN := ch.Bounds
			localCN.X += local.X
			localCN.Y += local.Y
			cn := osinput.AccessNode{
				ID: virtualAccessID(id, i), ParentID: uint64(id), Parent: -1,
				Bounds: geom.RectF{X: ch.Bounds.X + bounds.X, Y: ch.Bounds.Y + bounds.Y, W: ch.Bounds.W, H: ch.Bounds.H},
				Role:   ca.Role, Label: ca.Label, Value: ca.Value, Placeholder: ca.Placeholder,
				Description: ca.Description, TestID: ca.TestID, KeyShortcuts: ca.KeyShortcuts, RoleDescription: ca.RoleDescription,
				States: ca.States, Actions: ca.Actions, Min: ca.Min, Max: ca.Max, Now: ca.Now, Step: ca.Step,
				SelStart: ca.SelStart, SelEnd: ca.SelEnd, TextRuns: ca.TextRuns, LineBoxes: ca.LineBoxes,
				Level: ca.Level, PosInSet: ca.PosInSet, SetSize: ca.SetSize,
				RowCount: ca.RowCount, ColCount: ca.ColCount, RowIndex: ca.RowIndex, ColIndex: ca.ColIndex, RowSpan: ca.RowSpan, ColSpan: ca.ColSpan,
				Current: ca.Current, AutoComplete: ca.AutoComplete, HasPopup: ca.HasPopup,
			}
			v.enc.AddAccessNodeAt(cn, localCN)
		}
	}
	return an, true
}

func (v *View) handleAccessAction(ev osinput.SurfaceEvent) bool {
	topModal := v.topModalPortal()
	allowed := func(id NodeID) bool {
		return v.nodeAlive(id) && v.isNodeVisibleInTree(id) && (topModal == nil || v.isDescendantOrEqual(id, topModal.node) || v.isInModalExemptPortal(id))
	}
	aev := input.AccessActionEvent{Text: ev.Text, From: ev.From, To: ev.To}
	if hostID, idx, isVirt := decodeVirtualAccessID(ev.ID); isVirt {
		prov, ok := v.accessProviders[hostID]
		return allowed(hostID) && ok && prov != nil && idx >= 0 && idx < prov.AccessChildCount() && prov.AccessAction(idx, ev.Action, aev)
	}
	id := NodeID(ev.ID)
	if !allowed(id) {
		return false
	}
	if a, ok := v.accesses[id]; ok && a.OnAction != nil && a.OnAction(ev.Action, aev) {
		return true
	}
	switch ev.Action {
	case input.AccessFocus:
		return v.setFocusedNode(id, FocusOpts{}, true)
	case input.AccessScrollIntoView:
		v.execScrollIntoViewID(id, ScrollIntoOpts{Margin: PadAll(8)})
		return true
	case input.AccessPress:
		if !v.isNodeDisabled(id) {
			clickEv := ev
			clickEv.Kind = osinput.PointerUp
			handled, _ := v.dispatchInputPath(id, clickEv, true)
			return handled
		}
	}
	return false
}
