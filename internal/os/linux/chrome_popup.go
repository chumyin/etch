//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"math"
	"strings"

	wlxdg "github.com/ekesti/wlx/proto/xdg"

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
	popupSubmenuGap    = 0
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
	xdgSurf    wlxdg.Surface
	xdgPop     wlxdg.Popup

	rows          []popupMenuRow
	width         int
	height        int
	contentHeight int
	scrollY       int
	scale         float64
	hasChecks     bool
	hoverIdx      int
	pressedIdx    int
	openSubIdx    int
	grabSerial    uint32
	done          bool
	chosenID      int
	configured    bool
	dark          bool
	rtl           bool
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

func (pm *popupMenu) containsSurface(cs chromeSurface) bool {
	if pm == nil || cs == nil {
		return false
	}
	for cur := pm.rootMenu(); cur != nil; cur = cur.child {
		if cur == cs {
			return true
		}
	}
	return false
}

func (pm *popupMenu) textX() int {
	if pm.hasChecks {
		return popupCheckTextX
	}
	return popupTextX
}

func (b *Backend) showPopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if m == nil || len(m.Items) == 0 || b.wl.Compositor.IsZero() || b.wl.XdgWmBase.IsZero() || b.wl.Shm.IsZero() {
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
			if w.visible && !w.closed && !w.xdgSurface.IsZero() {
				parent = w
				break
			}
		}
	}
	if parent == nil || parent.xdgSurface.IsZero() {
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

func (b *Backend) createPopupMenu(items []*driver.MenuItem, rtl bool, parent *window, parentXdgSurf wlxdg.Surface, parentMenu *popupMenu, anchor driver.Rect, grab bool) *popupMenu {
	var grabSerial uint32
	if parentMenu != nil {
		grabSerial = parentMenu.rootMenu().grabSerial
	} else {
		grabSerial = b.grabSerial()
	}
	pm := &popupMenu{
		b:          b,
		parent:     parent,
		parentMenu: parentMenu,
		scale:      chromeScaleFor(b, parent),
		hoverIdx:   -1,
		pressedIdx: -1,
		openSubIdx: -1,
		grabSerial: grabSerial,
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
	pm.contentHeight = y + popupPadY
	pm.height = pm.contentHeight

	if !pm.layer.initSurface(b, pm) {
		return nil
	}
	xdgSurf, err := b.wl.XdgWmBase.GetXdgSurface(pm.layer.surface)
	if err != nil {
		pm.layer.destroy(pm)
		return nil
	}
	pm.xdgSurf = xdgSurf
	pm.xdgSurf.SetListener(wlxdg.SurfaceListener{
		Configure: func(serial uint32) {
			_ = pm.xdgSurf.AckConfigure(serial)
			pm.configured = true
			pm.render()
		},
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
	posObj, err := b.buildPositioner(driver.Flyout{
		Anchor: anchor,
		Side:   side,
		Align:  align,
		Gap:    gap,
	}, pm.width, pm.height)
	if err != nil {
		_ = pm.xdgSurf.Destroy()
		pm.xdgSurf = wlxdg.Surface{}
		pm.layer.destroy(pm)
		return nil
	}
	if !grab {
		// Submenus must flip cleanly to the opposite side of the parent menu
		// rather than sliding horizontally on top of parent items.
		_ = posObj.SetConstraintAdjustment(xdgConstraintSubmenu)
	}
	xdgPop, err := pm.xdgSurf.GetPopup(parentXdgSurf, posObj)
	_ = posObj.Destroy()
	if err != nil {
		_ = pm.xdgSurf.Destroy()
		pm.xdgSurf = wlxdg.Surface{}
		pm.layer.destroy(pm)
		return nil
	}
	pm.xdgPop = xdgPop
	// Grab both root and child submenus with the same serial so Mutter keeps
	// the entire cascade in one valid grab tree.
	if !b.seat().IsZero() && pm.grabSerial != 0 {
		_ = pm.xdgPop.Grab(b.seat(), pm.grabSerial)
	}
	pm.xdgPop.SetListener(wlxdg.PopupListener{
		Configure: func(_, _, _, h int32) {
			ch := int(h)
			if ch > 0 {
				if ch < pm.contentHeight {
					pm.height = max(ch, popupRowHeight+2*popupPadY)
				} else {
					pm.height = pm.contentHeight
				}
				pm.clampScroll()
			}
		},
		PopupDone: func() {
			if pm.parentMenu != nil {
				pm.parentMenu.closeChild()
			} else {
				pm.done = true
			}
		},
	})

	_ = pm.layer.surface.Commit()
	b.flush()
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
	if !row.hasSubmenuItems() || pm.xdgSurf.IsZero() {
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
	anchor := driver.Rect{X: 0, Y: row.y - pm.scrollY - popupPadY, Width: pm.width, Height: row.h}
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

func (pm *popupMenu) clampScroll() {
	maxScroll := max(pm.contentHeight-pm.height, 0)
	if pm.scrollY < 0 {
		pm.scrollY = 0
	} else if pm.scrollY > maxScroll {
		pm.scrollY = maxScroll
	}
}

func (pm *popupMenu) ensureRowVisible(idx int) {
	if idx < 0 || idx >= len(pm.rows) || pm.contentHeight <= pm.height {
		return
	}
	row := pm.rows[idx]
	if row.y < pm.scrollY+popupPadY {
		pm.scrollY = row.y - popupPadY
	} else if row.y+row.h > pm.scrollY+pm.height-popupPadY {
		pm.scrollY = row.y + row.h - pm.height + popupPadY
	}
	pm.clampScroll()
}

func (pm *popupMenu) stepSelection(dir int) {
	n := len(pm.rows)
	if n == 0 || dir == 0 {
		return
	}
	start := pm.hoverIdx
	if start < 0 || start >= n {
		if dir > 0 {
			start = -1
		} else {
			start = n
		}
	}
	for step := 1; step <= n; step++ {
		next := ((start+dir*step)%n + n) % n
		if pm.rows[next].clickable() {
			pm.hoverIdx = next
			pm.ensureRowVisible(next)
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
	if pm.layer.surface.IsZero() {
		return
	}
	if !pm.xdgPop.IsZero() {
		_ = pm.xdgPop.Destroy()
		pm.xdgPop = wlxdg.Popup{}
	}
	if !pm.xdgSurf.IsZero() {
		_ = pm.xdgSurf.Destroy()
		pm.xdgSurf = wlxdg.Surface{}
	}
	pm.layer.destroy(pm)
}

func (pm *popupMenu) abort() {
	root := pm.rootMenu()
	root.done = true
	root.chosenID = 0
	root.destroy()
}

func (pm *popupMenu) render() {
	if !pm.configured || pm.layer.surface.IsZero() {
		return
	}
	pal := paletteFor(pm.dark)
	c := newBGRACanvasScaled(pm.width, pm.height, pm.scale)
	c.fillRoundRect(0, 0, pm.width, pm.height, popupCornerRadius, pal.bg)
	c.strokeRoundRect(0, 0, pm.width, pm.height, popupCornerRadius, pal.border)

	textX := pm.textX()
	for i, row := range pm.rows {
		ry := row.y - pm.scrollY
		if ry+row.h <= popupPadY-2 || ry >= pm.height-(popupPadY-2) {
			continue
		}
		if row.sep {
			c.fillHairlineH(popupSepPadX, ry+row.h/2, pm.width-2*popupSepPadX, pal.separator)
			continue
		}
		if i == pm.hoverIdx && row.item.Enabled {
			c.fillRoundRect(popupHoverInsetX, ry+popupHoverInsetY, pm.width-2*popupHoverInsetX, row.h-2*popupHoverInsetY, popupHoverRadius, pal.hover)
		}
		tc := pal.text
		if !row.item.Enabled {
			tc = pal.muted
		}
		cy := float64(ry) + float64(row.h)/2.0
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
	if pm.contentHeight > pm.height {
		// Re-stroke rounded border cleanly over clipped scroll content.
		c.strokeRoundRect(0, 0, pm.width, pm.height, popupCornerRadius, pal.border)
	}

	pm.layer.present(c, false)
}

func (pm *popupMenu) rowAt(x, y float64) int {
	if x < 0 || x >= float64(pm.width) || y < 0 || y >= float64(pm.height) {
		return -1
	}
	yi := int(y) + pm.scrollY
	for i, row := range pm.rows {
		if !row.sep && yi >= row.y && yi < row.y+row.h {
			return i
		}
	}
	return -1
}

func (pm *popupMenu) onPointerScroll(dy float64) {
	if pm.contentHeight <= pm.height || dy == 0 {
		return
	}
	prev := pm.scrollY
	pm.scrollY += int(math.Round(dy))
	pm.clampScroll()
	if pm.scrollY != prev {
		pm.render()
	}
}

func (pm *popupMenu) onPointerMove(x, y float64) {
	idx := pm.rowAt(x, y)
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
	pm.pressedIdx = -1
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

func (pm *popupMenu) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != etchMouseLeft {
		return
	}
	idx := pm.rowAt(x, y)
	if pressed {
		pm.pressedIdx = idx
		return
	}
	downIdx := pm.pressedIdx
	pm.pressedIdx = -1
	if idx >= 0 && idx == downIdx {
		pm.hoverIdx = idx
		pm.activateRow(idx, false)
	}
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
