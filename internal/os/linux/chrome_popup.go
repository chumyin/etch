//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"strings"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	popupPadY          = 6
	popupRowHeight     = 30
	popupSepHeight     = 9
	popupSepPadX       = 10
	popupMinWidth      = 150
	popupMaxWidth      = 460
	popupCornerRadius  = 8
	popupHoverInsetX   = 4
	popupHoverInsetY   = 1
	popupHoverRadius   = 5
	popupTextX         = 14
	popupCheckTextX    = 28
	popupCheckCenterX  = 15.0
	popupRadioRadius   = 3.2
	popupRightPad      = 14
	popupLabelTrailPad = 18
	popupRightColGap   = 22
	popupSubmenuGap    = 2
)

// formatAccelerator converts Etch cross-platform accelerator tokens to Linux display labels.
func formatAccelerator(acc string) string {
	if acc == "" {
		return ""
	}
	parts := strings.Split(acc, "+")
	for i, part := range parts {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "cmdorctrl", "commandorcontrol", "control", "ctrl":
			parts[i] = "Ctrl"
		case "cmd", "command", "super", "meta":
			parts[i] = "Super"
		case "option", "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		}
	}
	return strings.Join(parts, "+")
}

type popupMenuRow struct {
	item   *driver.MenuItem
	label  string
	accel  string
	hasSub bool
	y, h   int
	sep    bool
}

func (r popupMenuRow) clickable() bool {
	return !r.sep && r.item != nil && r.item.Enabled
}

func (r popupMenuRow) hasSubmenuItems() bool {
	return r.hasSub && r.item != nil && r.item.Submenu != nil && len(r.item.Submenu.Items) > 0
}

type popupMenu struct {
	layer      chromeLayer
	b          *Backend
	parent     *window
	parentMenu *popupMenu
	child      *popupMenu
	xdgSurf    uintptr
	xdgPop     uintptr

	rows       []popupMenuRow
	width      int
	height     int
	scale      float64
	hasChecks  bool
	hoverIdx   int
	openSubIdx int
	done       bool
	chosenID   int
	configured bool
	dark       bool
	rtl        bool
}

func (pm *popupMenu) rootMenu() *popupMenu {
	cur := pm
	for cur.parentMenu != nil {
		cur = cur.parentMenu
	}
	return cur
}

func (pm *popupMenu) deepest() *popupMenu {
	cur := pm.rootMenu()
	for cur.child != nil {
		cur = cur.child
	}
	return cur
}

func (pm *popupMenu) textX() int {
	if pm.hasChecks {
		return popupCheckTextX
	}
	return popupTextX
}

func (b *Backend) showPopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if m == nil || len(m.Items) == 0 || b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		return
	}
	parent := b.resolvePopupParent(pw)
	if parent == nil {
		return
	}

	b.abortActivePopup()

	ax, ay := int(b.pointerX), int(b.pointerY)
	if pos != nil {
		ax, ay = pos.X, pos.Y
	}
	// xdg_positioner anchors are relative to parent xdg_surface window geometry,
	// which starts at y = -parent.csdHeight() when the CSD titlebar is active.
	ay += parent.csdHeight()
	parent.held.LiftAll(b.mods, parent.send)

	root := b.createPopupMenu(m.Items, m.RightToLeft, parent, parent.xdgSurface, nil, driver.Rect{X: ax, Y: ay, Width: 1, Height: 1}, true)
	if root == nil {
		return
	}

	b.activePopup = root
	b.runChromeLoop(&root.done)
	if b.activePopup == root {
		b.activePopup = nil
	}
	chosen := root.chosenID
	root.destroy()

	if chosen != 0 {
		if !parent.closed && parent.h != nil {
			parent.h.MenuItemClicked(chosen)
		} else if b.h != nil {
			b.h.MenuItemClicked(chosen)
		}
	}
}

func (b *Backend) resolvePopupParent(pw driver.Window) *window {
	parent, _ := pw.(*window)
	if parent == nil {
		parent = b.pointerFocus
	}
	if parent == nil {
		for _, w := range b.windows {
			if w.visible && !w.closed && w.xdgSurface != 0 {
				parent = w
				break
			}
		}
	}
	if parent == nil || parent.xdgSurface == 0 {
		return nil
	}
	return parent
}

func (b *Backend) abortActivePopup() {
	if b.activePopup != nil {
		b.activePopup.abort()
		b.activePopup = nil
	}
}

func (b *Backend) createPopupMenu(items []*driver.MenuItem, rtl bool, parent *window, parentXdgSurf uintptr, parentMenu *popupMenu, anchor driver.Rect, grab bool) *popupMenu {
	pm := &popupMenu{
		b:          b,
		parent:     parent,
		parentMenu: parentMenu,
		scale:      chromeScaleFor(b, parent),
		hoverIdx:   -1,
		openSubIdx: -1,
		dark:       theme{b}.IsDark(),
		rtl:        rtl,
	}
	for _, it := range items {
		if it != nil && it.Visible && (it.Checked || it.Type == driver.MenuItemCheckbox || it.Type == driver.MenuItemRadio) {
			pm.hasChecks = true
			break
		}
	}

	textX := pm.textX()
	y := popupPadY
	maxW := popupMinWidth
	for _, it := range items {
		if it == nil || !it.Visible {
			continue
		}
		if it.Type == driver.MenuItemSeparator {
			pm.rows = append(pm.rows, popupMenuRow{item: it, y: y, h: popupSepHeight, sep: true})
			y += popupSepHeight
			continue
		}
		label := it.LabelWithSubtitleAndBadge()
		accel := formatAccelerator(it.Accelerator)
		hasSub := (it.Submenu != nil && len(it.Submenu.Items) > 0) || it.Type == driver.MenuItemSubmenu
		lw, _ := measureChromeText(label, 0, false)
		rowW := textX + lw + popupLabelTrailPad
		if accel != "" {
			aw, _ := measureChromeText(accel, 0, true)
			rowW += aw + popupRightColGap
		} else if hasSub {
			rowW += popupRightColGap
		}
		maxW = max(maxW, rowW)
		pm.rows = append(pm.rows, popupMenuRow{
			item:   it,
			label:  label,
			accel:  accel,
			hasSub: hasSub,
			y:      y,
			h:      popupRowHeight,
		})
		y += popupRowHeight
	}
	if len(pm.rows) == 0 {
		return nil
	}
	pm.width = min(maxW, popupMaxWidth)
	pm.height = y + popupPadY

	if !pm.layer.initSurface(b, pm) {
		return nil
	}
	wl := b.wl
	pm.xdgSurf = wl.create(b.xdgWmBase, xdgWmBaseGetXdgSurface, wl.ifaceXdgSurface, uint64(pm.layer.surface))
	wl.listen(pm.xdgSurf, func(op uint32, a []uint64) {
		if op == xdgSurfaceEvConfigure && len(a) > 0 {
			wl.call(pm.xdgSurf, xdgSurfaceAckConfigure, a[0])
			pm.configured = true
			pm.render()
		}
	})

	align := driver.AlignStart
	if rtl {
		align = driver.AlignEnd
	}
	side := driver.SideBottom
	gap := 0
	if !grab {
		side = driver.SideRight
		align = driver.AlignStart
		gap = popupSubmenuGap
	}
	posObj := b.buildPositioner(driver.Flyout{
		Anchor: anchor,
		Side:   side,
		Align:  align,
		Gap:    gap,
	}, pm.width, pm.height)
	if !grab {
		// Submenus must flip cleanly to the opposite side of the parent menu
		// rather than sliding horizontally on top of parent items.
		wl.call(posObj, xdgPositionerSetConstraintAdjustment, xdgConstraintSubmenu)
	}
	pm.xdgPop = wl.create(pm.xdgSurf, xdgSurfaceGetPopup, wl.ifaceXdgPopup, uint64(parentXdgSurf), uint64(posObj))
	wl.marshalDestroy(posObj, wlOpDestroy)
	if grab && b.seat != 0 && b.lastInputSerial != 0 {
		wl.call(pm.xdgPop, xdgPopupGrab, uint64(b.seat), uint64(b.lastInputSerial))
	}
	wl.listen(pm.xdgPop, func(op uint32, _ []uint64) {
		if op == xdgPopupEvDone {
			if pm.parentMenu != nil {
				pm.parentMenu.closeChild()
			} else {
				pm.done = true
			}
		}
	})

	wl.commit(pm.layer.surface)
	wl.displayFlush(b.display)
	return pm
}

func (pm *popupMenu) closeChild() {
	if pm.child == nil {
		pm.openSubIdx = -1
		return
	}
	child := pm.child
	pm.child = nil
	pm.openSubIdx = -1
	child.destroy()
}

func (pm *popupMenu) openSubmenu(rowIdx int, selectFirst bool) {
	if rowIdx < 0 || rowIdx >= len(pm.rows) {
		return
	}
	row := pm.rows[rowIdx]
	if !row.hasSubmenuItems() || pm.xdgSurf == 0 {
		return
	}
	if pm.openSubIdx == rowIdx && pm.child != nil {
		if selectFirst {
			pm.child.selectFirst()
		}
		return
	}
	pm.closeChild()
	// Anchor spans the full width of the parent popup so SideRight places the
	// submenu outside the right edge, and FLIP_X flips it outside the left edge.
	anchor := driver.Rect{X: 0, Y: row.y - popupPadY, Width: pm.width, Height: row.h}
	child := pm.b.createPopupMenu(row.item.Submenu.Items, pm.rtl, pm.parent, pm.xdgSurf, pm, anchor, false)
	if child == nil {
		return
	}
	pm.child = child
	pm.openSubIdx = rowIdx
	if selectFirst {
		child.selectFirst()
	}
}

func (pm *popupMenu) selectFirst() {
	for i, row := range pm.rows {
		if row.clickable() {
			pm.hoverIdx = i
			pm.render()
			return
		}
	}
}

func (pm *popupMenu) stepSelection(dir int) {
	n := len(pm.rows)
	for step := 1; step <= n; step++ {
		next := (pm.hoverIdx + dir*step + n) % n
		if pm.rows[next].clickable() {
			pm.hoverIdx = next
			pm.render()
			return
		}
	}
}

func (pm *popupMenu) activateRow(idx int, selectFirst bool) {
	if idx < 0 || idx >= len(pm.rows) || !pm.rows[idx].clickable() {
		return
	}
	row := pm.rows[idx]
	if row.hasSubmenuItems() {
		pm.openSubmenu(idx, selectFirst)
		return
	}
	root := pm.rootMenu()
	root.chosenID = row.item.ID
	root.done = true
}

func (pm *popupMenu) destroy() {
	// Wayland xdg_popup requires destroying child popups before their parent.
	pm.closeChild()
	if pm.layer.surface == 0 {
		return
	}
	pm.layer.destroy(pm, pm.xdgPop, pm.xdgSurf)
	pm.xdgPop = 0
	pm.xdgSurf = 0
}

func (pm *popupMenu) abort() {
	root := pm.rootMenu()
	root.done = true
	root.chosenID = 0
	root.destroy()
}

func (pm *popupMenu) render() {
	if !pm.configured || pm.layer.surface == 0 {
		return
	}
	pal := paletteFor(pm.dark)
	c := newBGRACanvasScaled(pm.width, pm.height, pm.scale)
	c.fillRoundRect(0, 0, pm.width, pm.height, popupCornerRadius, pal.bg)
	c.strokeRoundRect(0, 0, pm.width, pm.height, popupCornerRadius, pal.border)

	textX := pm.textX()
	for i, row := range pm.rows {
		if row.sep {
			c.fillHairlineH(popupSepPadX, row.y+row.h/2, pm.width-2*popupSepPadX, pal.separator)
			continue
		}
		if i == pm.hoverIdx && row.item.Enabled {
			c.fillRoundRect(popupHoverInsetX, row.y+popupHoverInsetY, pm.width-2*popupHoverInsetX, row.h-2*popupHoverInsetY, popupHoverRadius, pal.hover)
		}
		tc := pal.text
		if !row.item.Enabled {
			tc = pal.muted
		}
		cy := float64(row.y) + float64(row.h)/2.0
		if row.item.Checked {
			if row.item.Type == driver.MenuItemRadio {
				c.drawCircle(popupCheckCenterX, cy, popupRadioRadius, pal.accent)
			} else {
				c.drawCheckmark(popupCheckCenterX, cy, pal.accent)
			}
		}

		label := row.label
		if label == "" {
			label = row.item.Label
		}
		c.drawChromeTextCentered(textX, cy, label, false, tc)

		if row.accel != "" {
			aw, _ := measureChromeText(row.accel, 0, true)
			c.drawChromeTextCentered(pm.width-popupRightPad-aw, cy, row.accel, true, pal.muted)
		} else if row.hasSub {
			c.drawSubmenuChevron(float64(pm.width-popupRightPad), cy, pal.muted)
		}
	}

	pm.layer.present(c, false)
}

func (pm *popupMenu) onPointerMove(_, y float64) {
	idx := -1
	yi := int(y)
	for i, row := range pm.rows {
		if !row.sep && yi >= row.y && yi < row.y+row.h {
			idx = i
			break
		}
	}
	if idx != pm.hoverIdx {
		pm.hoverIdx = idx
		pm.render()
	}
	if idx >= 0 && idx < len(pm.rows) && pm.rows[idx].clickable() && pm.rows[idx].hasSub {
		pm.openSubmenu(idx, false)
	} else if pm.child != nil {
		pm.closeChild()
	}
}

func (pm *popupMenu) onPointerLeave() {
	if pm.child != nil && pm.openSubIdx >= 0 {
		// Keep the submenu's parent row highlighted while the pointer moves
		// from the parent menu into the open submenu.
		if pm.hoverIdx != pm.openSubIdx {
			pm.hoverIdx = pm.openSubIdx
			pm.render()
		}
		return
	}
	if pm.hoverIdx != -1 {
		pm.hoverIdx = -1
		pm.render()
	}
}

func (pm *popupMenu) onPointerButton(btn int, pressed bool, _, y float64) {
	if btn != etchMouseLeft || pressed {
		return
	}
	pm.onPointerMove(0, y)
	pm.activateRow(pm.hoverIdx, false)
}

func (pm *popupMenu) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	target := pm.deepest()
	switch key {
	case driver.KeyEscape, driver.KeyLeft:
		if target.parentMenu != nil {
			target.parentMenu.closeChild()
		} else {
			target.done = true
		}
	case driver.KeyDown:
		target.stepSelection(1)
	case driver.KeyUp:
		target.stepSelection(-1)
	case driver.KeyRight:
		if target.hoverIdx >= 0 && target.hoverIdx < len(target.rows) && target.rows[target.hoverIdx].clickable() && target.rows[target.hoverIdx].hasSub {
			target.openSubmenu(target.hoverIdx, true)
		}
	case driver.KeyEnter, driver.KeySpace:
		target.activateRow(target.hoverIdx, true)
	}
}
