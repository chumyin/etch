package overlay

import (
	"math"
	"slices"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type menuFlyoutSession struct {
	cfg        menuPanelCfg
	parentCtx  *ui.Ctx
	rev        *ui.State[int]
	rtl        bool
	wasShown   bool
	fallback   bool
	rootAnchor geom.RectF
	levels     []*menuFlyoutLevel
}

type menuFlyoutLevel struct {
	subIdx          int
	hilite          int
	openSub         int
	pendingSubClose bool
	hoverSubPanel   bool
	pendingFocusDir int
	needsFocus      bool
	roving          *focus.RovingController
	ta              focus.Typeahead
	itemRefs        []*ui.Ref
	itemBounds      []geom.RectF
	panelRef        *ui.Ref
	handle          ui.FlyoutHandle
}

// Dispose closes all open OS flyout levels when the enclosing scope unmounts.
func (s *menuFlyoutSession) Dispose() {
	s.closeFrom(0)
}

func renderMenuFlyout(c *ui.Ctx, shown bool, cfg menuPanelCfg) bool {
	sess := ui.Use(c, func() *menuFlyoutSession {
		return &menuFlyoutSession{rev: ui.NewState(0)}
	})
	_ = sess.rev.Get(c)
	sess.cfg = cfg
	sess.parentCtx = c
	sess.rtl = c.Env().RightToLeft

	if !shown {
		sess.wasShown = false
		sess.closeFrom(0)
		// If we had fallen back to in-window Portal during this open cycle,
		// return false so any exit transition finishes cleanly in-window.
		return !sess.fallback
	}

	if !sess.wasShown {
		sess.wasShown = true
		sess.fallback = false
	}
	if sess.fallback {
		return false
	}

	anchor := sess.resolveRootAnchor()
	if len(sess.levels) == 0 {
		if !sess.openRoot(anchor) {
			sess.fallback = true
			return false
		}
		return true
	}

	if anchor != sess.rootAnchor && (anchor.W > 0 || anchor.H > 0 || cfg.flyoutIsContext) {
		sess.rootAnchor = anchor
		sess.closeFrom(1)
		if len(sess.levels) > 0 {
			sess.levels[0].openSub = -1
			sess.levels[0].pendingSubClose = false
			sess.levels[0].handle.SetAnchor(anchor)
		}
	}

	sess.syncAndInvalidate()
	return true
}

func (s *menuFlyoutSession) resolveRootAnchor() geom.RectF {
	if s.cfg.flyoutHasAnchor {
		if s.cfg.flyoutIsContext || s.cfg.flyoutAnchor.W > 0 || s.cfg.flyoutAnchor.H > 0 {
			return s.cfg.flyoutAnchor
		}
	}
	if s.cfg.anchorRef != nil {
		if b, ok := s.cfg.anchorRef.Bounds(); ok {
			return b
		}
	}
	return s.cfg.flyoutAnchor
}

func (s *menuFlyoutSession) rootPlacement() (placement string, gap int) {
	if s.cfg.flyoutIsContext {
		if s.rtl {
			return "bottom-end", 0
		}
		return "bottom-start", 0
	}
	return flyoutPlacementFromAnchor(s.cfg.anchor, s.rtl), int(math.Round(float64(s.cfg.anchor.Offset)))
}

func (s *menuFlyoutSession) submenuPlacement() string {
	if s.cfg.submenuSide == ui.AnchorLeft || (s.cfg.submenuSide == 0 && s.rtl) {
		return "left-start"
	}
	return "right-start"
}

func flyoutPlacementFromAnchor(a ui.AnchorOpts, rtl bool) string {
	side := "bottom"
	switch a.Side {
	case ui.AnchorTop:
		side = "top"
	case ui.AnchorLeft:
		side = "left"
	case ui.AnchorRight:
		side = "right"
	}
	switch a.Align {
	case ui.AnchorCenter:
		return side
	case ui.AnchorEnd:
		if (side == "bottom" || side == "top") && rtl {
			return side + "-start"
		}
		return side + "-end"
	default:
		if (side == "bottom" || side == "top") && rtl {
			return side + "-end"
		}
		return side + "-start"
	}
}

func (s *menuFlyoutSession) newLevel(subIdx int, initFocusDir int) *menuFlyoutLevel {
	return &menuFlyoutLevel{
		subIdx:          subIdx,
		hilite:          -1,
		openSub:         -1,
		pendingFocusDir: initFocusDir,
		needsFocus:      true,
		roving: focus.NewRovingController(focus.RovingOpts{
			Orientation: focus.Vertical,
			Loop:        s.cfg.loop,
		}, 0),
		ta:       focus.Typeahead{ResetDelay: s.cfg.typeaheadReset},
		panelRef: ui.NewRef(),
	}
}

func (s *menuFlyoutSession) openRoot(anchor geom.RectF) bool {
	if s.parentCtx == nil {
		return false
	}
	initDir := 0
	if s.cfg.initialFocusDir != nil {
		initDir = *s.cfg.initialFocusDir
		*s.cfg.initialFocusDir = 0
	}
	placement, gap := s.rootPlacement()
	lv := s.newLevel(-1, initDir)
	spec := ui.FlyoutSpec{
		Anchor:    anchor,
		Placement: placement,
		Gap:       gap,
		Material:  s.cfg.flyoutMaterial,
		Radius:    s.cfg.flyoutRadius,
		FadeIn:    s.cfg.flyoutFadeIn,
	}
	s.rootAnchor = anchor
	s.levels = append(s.levels[:0], lv)
	h := s.parentCtx.OpenFlyout(spec, func(fc *ui.Ctx) {
		s.buildLevel(fc, lv)
	})
	if h == nil {
		s.levels = s.levels[:0]
		return false
	}
	lv.handle = h
	h.OnClose(func() { s.onLevelClosed(lv) })
	h.Show(true)
	return true
}

func (s *menuFlyoutSession) openSubmenu(parentLevelIdx, itemIdx int, takeFocus bool, initFocusDir int) bool {
	if s.parentCtx == nil || parentLevelIdx < 0 || parentLevelIdx >= len(s.levels) {
		return false
	}
	// If already open for this exact item, just update focus if requested.
	if next := parentLevelIdx + 1; next < len(s.levels) && s.levels[next].subIdx == itemIdx {
		subLv := s.levels[next]
		if takeFocus {
			if initFocusDir != 0 {
				subLv.pendingFocusDir = initFocusDir
			}
			subLv.needsFocus = true
			subLv.handle.Focus()
			subLv.handle.Invalidate()
		}
		return true
	}
	s.closeFrom(parentLevelIdx + 1)

	above := s.levels[parentLevelIdx]
	var row geom.RectF
	if itemIdx >= 0 && itemIdx < len(above.itemBounds) {
		row = above.itemBounds[itemIdx]
	}
	if row.W <= 0 && row.H <= 0 && itemIdx >= 0 && itemIdx < len(above.itemRefs) && above.itemRefs[itemIdx] != nil {
		if b, ok := above.itemRefs[itemIdx].Bounds(); ok {
			row = b
		}
	}
	pad := float64(s.cfg.flyoutSubmenuPad)
	anchor := geom.RectF{
		X: row.X,
		Y: row.Y - pad,
		W: row.W,
		H: row.H + 2*pad,
	}

	lv := s.newLevel(itemIdx, initFocusDir)
	lv.needsFocus = takeFocus
	spec := ui.FlyoutSpec{
		Parent:    above.handle,
		Anchor:    anchor,
		Placement: s.submenuPlacement(),
		Material:  s.cfg.flyoutMaterial,
		Radius:    s.cfg.flyoutRadius,
		FadeIn:    s.cfg.flyoutFadeIn,
	}
	s.levels = append(s.levels, lv)
	h := s.parentCtx.OpenFlyout(spec, func(fc *ui.Ctx) {
		s.buildLevel(fc, lv)
	})
	if h == nil {
		s.levels = s.levels[:len(s.levels)-1]
		return false
	}
	lv.handle = h
	h.OnClose(func() { s.onLevelClosed(lv) })
	h.Show(takeFocus)
	return true
}

func (s *menuFlyoutSession) closeFrom(k int) {
	if k < 0 {
		k = 0
	}
	if k >= len(s.levels) {
		return
	}
	gone := append([]*menuFlyoutLevel(nil), s.levels[k:]...)
	s.levels = s.levels[:k]
	for i := len(gone) - 1; i >= 0; i-- {
		if gone[i].handle != nil {
			gone[i].handle.Close()
		}
	}
}

func (s *menuFlyoutSession) onLevelClosed(lv *menuFlyoutLevel) {
	k := slices.Index(s.levels, lv)
	if k < 0 {
		return
	}
	// Close any deeper child levels first so teardown runs deepest-first.
	if k+1 < len(s.levels) {
		s.closeFrom(k + 1)
	}
	s.levels = s.levels[:k]
	if k == 0 {
		if s.cfg.onOutsidePortal != nil {
			s.cfg.onOutsidePortal()
		}
		if s.cfg.onCloseAll != nil {
			s.cfg.onCloseAll(focus.DismissOutside)
		}
		return
	}
	parent := s.levels[k-1]
	parent.openSub = -1
	parent.pendingSubClose = false
	parent.hoverSubPanel = false
	parent.needsFocus = true
	if parent.handle != nil {
		parent.handle.Invalidate()
	}
}

func (s *menuFlyoutSession) dismissAll(reason focus.DismissReason) {
	s.closeFrom(0)
	if s.cfg.onCloseAll != nil {
		s.cfg.onCloseAll(reason)
	}
}

func (s *menuFlyoutSession) syncAndInvalidate() {
	// Ensure open submenus still correspond to valid enabled MenuSubmenu items.
	items := flattenMenuItems(s.cfg.items)
	for k := 1; k < len(s.levels); k++ {
		subIdx := s.levels[k].subIdx
		if subIdx < 0 || subIdx >= len(items) || items[subIdx].Kind != MenuSubmenu || items[subIdx].Disabled {
			s.closeFrom(k)
			if k-1 < len(s.levels) {
				s.levels[k-1].openSub = -1
				s.levels[k-1].pendingSubClose = false
			}
			break
		}
		items = flattenMenuItems(items[subIdx].Children)
	}
	for _, lv := range s.levels {
		if lv.handle != nil {
			lv.handle.Invalidate()
		}
	}
}

func (s *menuFlyoutSession) itemsForLevel(k int) ([]MenuItem, string, bool) {
	if k < 0 || k >= len(s.levels) {
		return nil, "", false
	}
	items := flattenMenuItems(s.cfg.items)
	label := s.cfg.label
	for i := 1; i <= k; i++ {
		subIdx := s.levels[i].subIdx
		if subIdx < 0 || subIdx >= len(items) || items[subIdx].Kind != MenuSubmenu || items[subIdx].Disabled {
			return nil, "", false
		}
		label = items[subIdx].Label
		items = flattenMenuItems(items[subIdx].Children)
	}
	return items, label, true
}

func (s *menuFlyoutSession) buildLevel(fc *ui.Ctx, lv *menuFlyoutLevel) {
	k := slices.Index(s.levels, lv)
	items, label, ok := s.itemsForLevel(k)
	if !ok {
		return
	}

	lv.roving.SetOpts(focus.RovingOpts{
		Orientation: focus.Vertical,
		Loop:        s.cfg.loop,
	})
	lv.ta.ResetDelay = s.cfg.typeaheadReset

	if cap(lv.itemRefs) < len(items) {
		grown := make([]*ui.Ref, len(items))
		copy(grown, lv.itemRefs)
		lv.itemRefs = grown
	} else {
		lv.itemRefs = lv.itemRefs[:len(items)]
	}
	for i := range items {
		if lv.itemRefs[i] == nil {
			lv.itemRefs[i] = ui.NewRef()
		}
	}
	if cap(lv.itemBounds) < len(items) {
		grown := make([]geom.RectF, len(items))
		copy(grown, lv.itemBounds)
		lv.itemBounds = grown
	} else {
		lv.itemBounds = lv.itemBounds[:len(items)]
	}

	setSize := 0
	for i := range items {
		if items[i].Kind != MenuSeparator && items[i].Kind != MenuGroup {
			setSize++
		}
	}

	lv.roving.Begin(len(items))
	for i := range items {
		lv.roving.Register(i, lv.itemRefs[i], !isMenuNavigable(items[i]))
	}
	initFocusTarget := -1
	if lv.needsFocus && lv.pendingFocusDir != 0 {
		var ok bool
		if lv.pendingFocusDir > 0 {
			initFocusTarget, ok = lv.roving.FirstEnabled()
		} else {
			initFocusTarget, ok = lv.roving.LastEnabled()
		}
		if ok {
			lv.hilite = initFocusTarget
		} else {
			initFocusTarget = -1
		}
	}

	currentIdx := func() int {
		for i, r := range lv.itemRefs {
			if r != nil && r.IsFocused() {
				return i
			}
		}
		if lv.hilite >= 0 && lv.hilite < len(items) {
			return lv.hilite
		}
		return -1
	}

	moveTo := func(idx int) {
		if idx < 0 || idx >= len(items) || !isMenuNavigable(items[idx]) {
			return
		}
		lv.hilite = idx
		lv.roving.FocusItem(idx)
		if lv.handle != nil {
			lv.handle.Invalidate()
		}
	}

	closeSubmenuToParent := func() {
		levelIdx := slices.Index(s.levels, lv)
		if levelIdx <= 0 {
			return
		}
		parent := s.levels[levelIdx-1]
		s.closeFrom(levelIdx)
		parent.openSub = -1
		parent.pendingSubClose = false
		parent.hoverSubPanel = false
		parent.needsFocus = true
		if parent.handle != nil {
			parent.handle.Focus()
			parent.handle.Invalidate()
		}
	}

	activateIdx := func(idx int) {
		if idx < 0 || idx >= len(items) || !isMenuNavigable(items[idx]) {
			return
		}
		it := items[idx]
		if it.Kind == MenuSubmenu {
			levelIdx := slices.Index(s.levels, lv)
			lv.hilite = idx
			lv.openSub = idx
			lv.pendingSubClose = false
			s.openSubmenu(levelIdx, idx, true, 1)
			if lv.handle != nil {
				lv.handle.Invalidate()
			}
			return
		}
		closeSel := it.Kind == MenuAction
		switch s.cfg.closeOnSelect {
		case MenuCloseAlways:
			closeSel = true
		case MenuCloseNever:
			closeSel = false
		}
		if closeSel {
			s.dismissAll(focus.DismissSelection)
		}
		if it.OnSelect != nil {
			it.OnSelect()
		}
		if s.cfg.onSelect != nil {
			s.cfg.onSelect(it)
		}
		if !closeSel {
			s.rev.Set(s.rev.Peek() + 1)
			s.syncAndInvalidate()
		}
	}

	handleKeyDown := func(ev *ui.InputEvent) {
		cur := currentIdx()
		switch ev.Key {
		case input.KeyDown:
			if cur < 0 {
				if nxt, ok := lv.roving.FirstEnabled(); ok {
					moveTo(nxt)
					ev.StopPropagation()
				}
				return
			}
			if nxt, ok := lv.roving.Move(cur, 1); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyUp:
			if cur < 0 {
				if nxt, ok := lv.roving.LastEnabled(); ok {
					moveTo(nxt)
					ev.StopPropagation()
				}
				return
			}
			if nxt, ok := lv.roving.Move(cur, -1); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyHome:
			if nxt, ok := lv.roving.FirstEnabled(); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyEnd:
			if nxt, ok := lv.roving.LastEnabled(); ok {
				moveTo(nxt)
				ev.StopPropagation()
			}
		case input.KeyPageUp, input.KeyPageDown:
			if nxt, moved := lv.roving.HandleKey(fc, max(cur, 0), ev); moved {
				lv.hilite = nxt
				if lv.handle != nil {
					lv.handle.Invalidate()
				}
			}
		case input.KeyEnter, input.KeySpace:
			if cur >= 0 {
				activateIdx(cur)
				ev.StopPropagation()
			}
		case input.KeyRight:
			levelIdx := slices.Index(s.levels, lv)
			if cur >= 0 && items[cur].Kind == MenuSubmenu && !items[cur].Disabled {
				lv.openSub = cur
				lv.pendingSubClose = false
				s.openSubmenu(levelIdx, cur, true, 1)
				if lv.handle != nil {
					lv.handle.Invalidate()
				}
				ev.StopPropagation()
			} else if levelIdx == 0 && s.cfg.onBarNext != nil {
				s.cfg.onBarNext()
				ev.StopPropagation()
			}
		case input.KeyLeft:
			levelIdx := slices.Index(s.levels, lv)
			if levelIdx > 0 {
				closeSubmenuToParent()
				ev.StopPropagation()
			} else if s.cfg.onBarPrev != nil {
				s.cfg.onBarPrev()
				ev.StopPropagation()
			}
		case input.KeyEscape:
			levelIdx := slices.Index(s.levels, lv)
			if levelIdx > 0 {
				closeSubmenuToParent()
			} else {
				s.dismissAll(focus.DismissEscape)
			}
			ev.StopPropagation()
		default:
			if idx, ok := lv.ta.MatchKey(
				ev,
				len(items),
				max(cur, 0),
				func(i int) string { return items[i].Label },
				func(i int) bool { return !isMenuNavigable(items[i]) },
			); ok {
				moveTo(idx)
				ev.StopPropagation()
			}
		}
	}

	handleTextInput := func(ev *ui.InputEvent) {
		if ev.Text == "" || ev.Text == " " {
			return
		}
		cur := currentIdx()
		if idx, ok := lv.ta.MatchText(
			ev.Text,
			ev.Timestamp,
			len(items),
			max(cur, 0),
			func(i int) string { return items[i].Label },
			func(i int) bool { return !isMenuNavigable(items[i]) },
		); ok {
			moveTo(idx)
			ev.StopPropagation()
		}
	}

	st := OverlayState{
		Open:        true,
		InFlyout:    true,
		HasMaterial: fc.Env().ShowsMaterial,
	}

	panel := ui.Col(fc).
		Ref(lv.panelRef).
		Focusable().
		TabIndex(-1).
		Access(ui.Access{
			Role:   input.RoleMenu,
			Label:  label,
			States: input.AccessVertical,
		}).
		OnKeyDown(handleKeyDown).
		Input(ui.Input{
			OnTextInput: handleTextInput,
			OnPointerHover: func(entered bool, _ *ui.InputEvent) {
				levelIdx := slices.Index(s.levels, lv)
				if levelIdx > 0 && levelIdx-1 < len(s.levels) {
					parent := s.levels[levelIdx-1]
					parent.hoverSubPanel = entered
					if entered {
						parent.pendingSubClose = false
					}
				}
			},
		})

	if s.cfg.renderContainer != nil {
		s.cfg.renderContainer(fc, panel, st)
	}

	panel.Body(func() {
		ui.After(fc, lv.pendingSubClose && lv.openSub >= 0, 220*time.Millisecond, func() {
			levelIdx := slices.Index(s.levels, lv)
			if levelIdx >= 0 && lv.pendingSubClose && !lv.hoverSubPanel {
				lv.openSub = -1
				lv.pendingSubClose = false
				s.closeFrom(levelIdx + 1)
				if lv.handle != nil {
					lv.handle.Invalidate()
				}
			}
		})

		posInSet := 0
		for i := range items {
			idx := i
			it := items[i]
			nav := isMenuNavigable(it)
			subOpen := it.Kind == MenuSubmenu && lv.openSub == idx && !it.Disabled

			if it.Kind != MenuSeparator && it.Kind != MenuGroup {
				posInSet++
			}
			itemPosInSet := posInSet

			ui.Key(fc, idx, func() {
				if it.Kind == MenuSeparator {
					h := ui.Row(fc).Access(ui.Access{Role: input.RoleSeparator})
					if s.cfg.renderItem != nil {
						s.cfg.renderItem(fc, h, it, MenuRenderItemState{
							Disabled: true,
							Index:    idx,
							Count:    len(items),
						})
					}
					return
				}

				if it.Kind == MenuGroup {
					lbl := it.GroupLabel
					if lbl == "" {
						lbl = it.Label
					}
					h := ui.Row(fc).Access(ui.Access{Role: input.RoleHeading, Label: lbl})
					if s.cfg.renderItem != nil {
						s.cfg.renderItem(fc, h, it, MenuRenderItemState{
							Disabled: true,
							Index:    idx,
							Count:    len(items),
						})
					}
					return
				}

				var role input.AccessRole
				var states input.AccessStates
				var actions input.AccessActions
				var hasPopup input.AccessPopup

				if !it.Disabled {
					states |= input.AccessFocusable
					actions |= input.ActionPress
				} else {
					states |= input.AccessDisabled
				}

				switch it.Kind {
				case MenuCheckbox:
					role = input.RoleMenuItemCheckBox
					if it.Checked {
						states |= input.AccessChecked
					}
				case MenuRadio:
					role = input.RoleMenuItemRadio
					if it.Checked {
						states |= input.AccessChecked
					}
				case MenuSubmenu:
					role = input.RoleMenuItem
					hasPopup = input.PopupMenu
					states |= input.AccessExpandable
					if subOpen {
						states |= input.AccessExpanded
					}
					actions |= input.ActionExpand | input.ActionCollapse
				default:
					role = input.RoleMenuItem
				}

				itemRef := lv.itemRefs[idx]
				itemH := ui.Row(fc).
					Ref(itemRef).
					OnLayout(func(b, _ geom.RectF) {
						if idx < len(lv.itemBounds) {
							lv.itemBounds[idx] = b
						}
					}).
					Focusable().
					Disabled(it.Disabled).
					TabIndex(lv.roving.TabIndex(fc, idx)).
					Access(ui.Access{
						Role:         role,
						Label:        it.Label,
						KeyShortcuts: it.Shortcut,
						TestID:       it.ID,
						States:       states,
						HasPopup:     hasPopup,
						PosInSet:     itemPosInSet,
						SetSize:      setSize,
						Actions:      actions,
						OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
							if it.Disabled {
								return false
							}
							switch kind {
							case input.AccessPress:
								activateIdx(idx)
								return true
							case input.AccessExpand:
								if it.Kind == MenuSubmenu {
									levelIdx := slices.Index(s.levels, lv)
									lv.openSub = idx
									lv.pendingSubClose = false
									s.openSubmenu(levelIdx, idx, true, 1)
									if lv.handle != nil {
										lv.handle.Invalidate()
									}
									return true
								}
							case input.AccessCollapse:
								if it.Kind == MenuSubmenu && lv.openSub == idx {
									levelIdx := slices.Index(s.levels, lv)
									lv.openSub = -1
									lv.pendingSubClose = false
									s.closeFrom(levelIdx + 1)
									if lv.handle != nil {
										lv.handle.Invalidate()
									}
									return true
								}
							}
							return false
						},
					})
				lv.roving.Register(idx, itemRef, !nav)

				if nav {
					itemH = itemH.
						Cursor(input.CursorPointer).
						Input(ui.Input{
							OnPointerHover: func(entered bool, _ *ui.InputEvent) {
								if !entered {
									return
								}
								levelIdx := slices.Index(s.levels, lv)
								changed := lv.hilite != idx
								lv.hilite = idx
								lv.roving.SetActive(idx)
								itemRef.Focus(ui.FocusOpts{Quiet: true, PreventScroll: true})
								if levelIdx > 0 && lv.handle != nil {
									lv.handle.Focus()
								}
								if it.Kind == MenuSubmenu {
									lv.pendingSubClose = false
									if lv.openSub != idx {
										lv.openSub = idx
										s.openSubmenu(levelIdx, idx, false, 0)
										changed = true
									}
								} else if lv.openSub != -1 {
									if !lv.pendingSubClose {
										lv.pendingSubClose = true
										changed = true
									}
								}
								if changed && lv.handle != nil {
									lv.handle.Invalidate()
								}
							},
						}).
						OnClick(func(*ui.InputEvent) {
							activateIdx(idx)
						})
				}

				if s.cfg.renderItem != nil {
					s.cfg.renderItem(fc, itemH, it, MenuRenderItemState{
						Highlighted: idx == lv.hilite,
						Focused:     itemRef.IsFocused(),
						Disabled:    it.Disabled,
						Checked:     it.Checked,
						SubmenuOpen: subOpen,
						Index:       idx,
						Count:       len(items),
					})
				}
			})
		}

		if lv.needsFocus {
			lv.needsFocus = false
			lv.pendingFocusDir = 0
			switch {
			case initFocusTarget >= 0:
				lv.roving.FocusItem(initFocusTarget)
			case lv.hilite >= 0 && lv.hilite < len(lv.itemRefs) && lv.itemRefs[lv.hilite] != nil:
				lv.itemRefs[lv.hilite].Focus(ui.FocusOpts{Quiet: true})
			default:
				lv.panelRef.Focus(ui.FocusOpts{Quiet: true})
			}
		}
	})
}
