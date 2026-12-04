//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/ekesti/etch/internal/os/driver"
)

// chromeSurface handles pointer/keyboard input on lightweight wl_shm surfaces
// used by PopupMenu, ShowMessageBox, and hidden-titlebar controls.
type chromeSurface interface {
	onPointerMove(x, y float64)
	onPointerLeave()
	onPointerButton(btn int, pressed bool, x, y float64)
	onKey(key driver.Key, pressed bool)
}

// --- Pure-Go software canvas (premultiplied BGRA for WL_SHM_FORMAT_ARGB8888) ---

type chromePalette struct {
	bg          color.NRGBA
	surface     color.NRGBA
	border      color.NRGBA
	hover       color.NRGBA
	text        color.NRGBA
	muted       color.NRGBA
	accent      color.NRGBA
	accentText  color.NRGBA
	destructive color.NRGBA
	separator   color.NRGBA
}

func paletteFor(dark bool) chromePalette {
	if dark {
		return chromePalette{
			bg:          color.NRGBA{R: 32, G: 33, B: 36, A: 248},
			surface:     color.NRGBA{R: 45, G: 47, B: 52, A: 255},
			border:      color.NRGBA{R: 72, G: 75, B: 82, A: 255},
			hover:       color.NRGBA{R: 60, G: 64, B: 72, A: 255},
			text:        color.NRGBA{R: 238, G: 240, B: 244, A: 255},
			muted:       color.NRGBA{R: 158, G: 164, B: 174, A: 255},
			accent:      color.NRGBA{R: 53, G: 132, B: 228, A: 255},
			accentText:  color.NRGBA{R: 255, G: 255, B: 255, A: 255},
			destructive: color.NRGBA{R: 224, G: 68, B: 68, A: 255},
			separator:   color.NRGBA{R: 64, G: 67, B: 74, A: 255},
		}
	}
	return chromePalette{
		bg:          color.NRGBA{R: 250, G: 250, B: 252, A: 248},
		surface:     color.NRGBA{R: 238, G: 240, B: 244, A: 255},
		border:      color.NRGBA{R: 204, G: 208, B: 216, A: 255},
		hover:       color.NRGBA{R: 226, G: 230, B: 238, A: 255},
		text:        color.NRGBA{R: 28, G: 30, B: 34, A: 255},
		muted:       color.NRGBA{R: 108, G: 114, B: 124, A: 255},
		accent:      color.NRGBA{R: 42, G: 118, B: 218, A: 255},
		accentText:  color.NRGBA{R: 255, G: 255, B: 255, A: 255},
		destructive: color.NRGBA{R: 212, G: 52, B: 52, A: 255},
		separator:   color.NRGBA{R: 218, G: 222, B: 228, A: 255},
	}
}

type bgraCanvas struct {
	w, h int
	pix  []byte
}

func newBGRACanvas(w, h int) *bgraCanvas {
	return &bgraCanvas{w: w, h: h, pix: make([]byte, w*h*4)}
}

func (c *bgraCanvas) blendPixel(x, y int, col color.NRGBA) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || col.A == 0 {
		return
	}
	off := (y*c.w + x) * 4
	sa := uint32(col.A)
	sr := (uint32(col.R) * sa) / 255
	sg := (uint32(col.G) * sa) / 255
	sb := (uint32(col.B) * sa) / 255
	if sa == 255 {
		c.pix[off] = byte(sb)
		c.pix[off+1] = byte(sg)
		c.pix[off+2] = byte(sr)
		c.pix[off+3] = 255
		return
	}
	inv := 255 - sa
	c.pix[off] = byte(sb + (uint32(c.pix[off])*inv)/255)
	c.pix[off+1] = byte(sg + (uint32(c.pix[off+1])*inv)/255)
	c.pix[off+2] = byte(sr + (uint32(c.pix[off+2])*inv)/255)
	c.pix[off+3] = byte(sa + (uint32(c.pix[off+3])*inv)/255)
}

func (c *bgraCanvas) fillRect(x, y, w, h int, col color.NRGBA) {
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+w, c.w), min(y+h, c.h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			c.blendPixel(px, py, col)
		}
	}
}

func (c *bgraCanvas) fillRoundRect(x, y, w, h, r int, col color.NRGBA) {
	if r <= 0 {
		c.fillRect(x, y, w, h, col)
		return
	}
	r = min(r, min(w/2, h/2))
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+w, c.w), min(y+h, c.h)
	rf := float64(r)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			dx, dy := 0.0, 0.0
			if px < x+r {
				dx = float64(x+r) - (float64(px) + 0.5)
			} else if px >= x+w-r {
				dx = (float64(px) + 0.5) - float64(x+w-r)
			}
			if py < y+r {
				dy = float64(y+r) - (float64(py) + 0.5)
			} else if py >= y+h-r {
				dy = (float64(py) + 0.5) - float64(y+h-r)
			}
			if dx > 0 && dy > 0 {
				dist := math.Hypot(dx, dy)
				if dist > rf+0.5 {
					continue
				}
				if dist > rf-0.5 {
					cov := rf + 0.5 - dist
					aa := col
					aa.A = uint8(float64(col.A) * cov)
					c.blendPixel(px, py, aa)
					continue
				}
			}
			c.blendPixel(px, py, col)
		}
	}
}

func (c *bgraCanvas) strokeRoundRect(x, y, w, h, r int, col color.NRGBA) {
	c.fillRect(x+r, y, w-2*r, 1, col)
	c.fillRect(x+r, y+h-1, w-2*r, 1, col)
	c.fillRect(x, y+r, 1, h-2*r, col)
	c.fillRect(x+w-1, y+r, 1, h-2*r, col)
}

func (c *bgraCanvas) drawCircle(cx, cy, r float64, col color.NRGBA) {
	x0 := max(int(math.Floor(cx-r-1)), 0)
	y0 := max(int(math.Floor(cy-r-1)), 0)
	x1 := min(int(math.Ceil(cx+r+1)), c.w)
	y1 := min(int(math.Ceil(cy+r+1)), c.h)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			d := math.Hypot(float64(px)+0.5-cx, float64(py)+0.5-cy)
			if d > r+0.5 {
				continue
			}
			aa := col
			if d > r-0.5 {
				aa.A = uint8(float64(col.A) * (r + 0.5 - d))
			}
			c.blendPixel(px, py, aa)
		}
	}
}

func (c *bgraCanvas) drawLine(x0, y0, x1, y1 int, col color.NRGBA) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx, sy := -1, -1
	if x0 < x1 {
		sx = 1
	}
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		c.blendPixel(x0, y0, col)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// Adapter implementing image.Image / draw.Image so golang.org/x/image/font.Drawer
// draws directly onto premultiplied BGRA bgraCanvas without double-blending.
type bgraDrawTarget struct{ c *bgraCanvas }

func (t bgraDrawTarget) ColorModel() color.Model { return color.RGBAModel }
func (t bgraDrawTarget) Bounds() image.Rectangle { return image.Rect(0, 0, t.c.w, t.c.h) }
func (t bgraDrawTarget) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= t.c.w || y >= t.c.h {
		return color.RGBA{}
	}
	off := (y*t.c.w + x) * 4
	return color.RGBA{R: t.c.pix[off+2], G: t.c.pix[off+1], B: t.c.pix[off], A: t.c.pix[off+3]}
}
func (t bgraDrawTarget) Set(x, y int, col color.Color) {
	if x < 0 || y < 0 || x >= t.c.w || y >= t.c.h {
		return
	}
	r, g, b, a := col.RGBA()
	off := (y*t.c.w + x) * 4
	t.c.pix[off] = byte(b >> 8)
	t.c.pix[off+1] = byte(g >> 8)
	t.c.pix[off+2] = byte(r >> 8)
	t.c.pix[off+3] = byte(a >> 8)
}

var (
	chromeFaceOnce sync.Once
	chromeDefault  font.Face = basicfont.Face7x13
)

func chromeFace() font.Face {
	chromeFaceOnce.Do(func() {
		var candidates []string
		if out, err := exec.Command("fc-match", "-f", "%{file}", "sans-serif").Output(); err == nil {
			if p := strings.TrimSpace(string(out)); p != "" {
				candidates = append(candidates, p)
			}
		}
		candidates = append(candidates,
			"/usr/share/fonts/TTF/DejaVuSans.ttf",
			"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
			"/usr/share/fonts/noto/NotoSans-Regular.ttf",
			"/usr/share/fonts/gnu-free/FreeSans.ttf",
		)
		for _, p := range candidates {
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			f, err := opentype.Parse(raw)
			if err != nil {
				continue
			}
			if face, err := opentype.NewFace(f, &opentype.FaceOptions{
				Size:    10.5,
				DPI:     96,
				Hinting: font.HintingFull,
			}); err == nil {
				chromeDefault = face
				return
			}
		}
	})
	return chromeDefault
}

func (b *Backend) runChromeLoop(done *bool) {
	for !*done && !b.loop.quit.Load() {
		if err := b.loop.step(b.wl, b.display); err != nil {
			break
		}
	}
}

func (b *Backend) destroyChrome(surface uintptr, cs chromeSurface, shm *shmSwapchain, proxies ...uintptr) {
	delete(b.chromeSurfaces, surface)
	if b.chromePointer == cs {
		b.chromePointer = nil
	}
	if b.chromeKeyboard == cs {
		b.chromeKeyboard = nil
	}
	shm.destroy(b.wl)
	for _, p := range proxies {
		if p != 0 {
			b.wl.marshalDestroy(p, 0)
		}
	}
	if surface != 0 {
		b.wl.marshalDestroy(surface, 0)
	}
	b.wl.displayFlush(b.display)
}

func measureText(face font.Face, s string) int {
	return font.MeasureString(face, s).Ceil()
}

func (c *bgraCanvas) drawText(face font.Face, x, baselineY int, s string, col color.NRGBA) {
	d := font.Drawer{
		Dst:  bgraDrawTarget{c},
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(x, baselineY),
	}
	d.DrawString(s)
}

func wrapTextLines(face font.Face, text string, maxWidth int) []string {
	if text == "" {
		return nil
	}
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		cur := words[0]
		for _, w := range words[1:] {
			cand := cur + " " + w
			if maxWidth > 0 && measureText(face, cand) > maxWidth {
				lines = append(lines, cur)
				cur = w
			} else {
				cur = cand
			}
		}
		lines = append(lines, cur)
	}
	return lines
}

// --- Context PopupMenu (xdg_popup + wl_shm) ---

type popupMenuRow struct {
	item *driver.MenuItem
	y, h int
	sep  bool
}

type popupMenu struct {
	b       *Backend
	parent  *window
	surface uintptr
	xdgSurf uintptr
	xdgPop  uintptr
	shm     *shmSwapchain

	rows       []popupMenuRow
	width      int
	height     int
	hoverIdx   int
	done       bool
	chosenID   int
	configured bool
	dark       bool
}

func (b *Backend) showPopupMenu(m *driver.Menu, pw driver.Window, pos *driver.Point) {
	if m == nil || len(m.Items) == 0 || b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		return
	}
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
		return
	}

	face := chromeFace()
	pm := &popupMenu{
		b:        b,
		parent:   parent,
		shm:      newShmSwapchain(),
		hoverIdx: -1,
		dark:     theme{b}.IsDark(),
	}
	y := 6
	maxW := 160
	for _, it := range m.Items {
		if it == nil || !it.Visible {
			continue
		}
		if it.Type == driver.MenuItemSeparator {
			pm.rows = append(pm.rows, popupMenuRow{item: it, y: y, h: 9, sep: true})
			y += 9
			continue
		}
		lw := measureText(face, it.Label) + 48
		if it.Accelerator != "" {
			lw += measureText(face, it.Accelerator) + 24
		}
		if lw > maxW {
			maxW = lw
		}
		pm.rows = append(pm.rows, popupMenuRow{item: it, y: y, h: 28})
		y += 28
	}
	if len(pm.rows) == 0 {
		return
	}
	pm.width = min(maxW, 420)
	pm.height = y + 6

	ax, ay := int(b.pointerX), int(b.pointerY)
	if pos != nil {
		ax, ay = pos.X, pos.Y
	}

	wl := b.wl
	pm.surface = wl.create(b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if pm.surface == 0 {
		return
	}
	b.chromeSurfaces[pm.surface] = pm

	pm.xdgSurf = wl.create(b.xdgWmBase, 2 /* get_xdg_surface */, wl.ifaceXdgSurface, uint64(pm.surface))
	wl.listen(pm.xdgSurf, func(op uint32, a []uint64) {
		if op == 0 && len(a) > 0 {
			wl.call(pm.xdgSurf, 4 /* ack_configure */, a[0])
			pm.configured = true
			pm.render()
		}
	})

	align := driver.AlignStart
	if m.RightToLeft {
		align = driver.AlignEnd
	}
	posObj := b.buildPositioner(driver.Flyout{
		Anchor: driver.Rect{X: ax, Y: ay, Width: 1, Height: 1},
		Align:  align,
	}, pm.width, pm.height)
	pm.xdgPop = wl.create(pm.xdgSurf, 2 /* get_popup */, wl.ifaceXdgPopup, uint64(parent.xdgSurface), uint64(posObj))
	wl.marshalDestroy(posObj, 0)
	if b.seat != 0 && b.lastInputSerial != 0 {
		wl.call(pm.xdgPop, 1 /* grab */, uint64(b.seat), uint64(b.lastInputSerial))
	}
	wl.listen(pm.xdgPop, func(op uint32, _ []uint64) {
		if op == 1 { // popup_done
			pm.done = true
		}
	})

	parent.held.LiftAll(b.mods, parent.send)
	wl.commit(pm.surface)
	wl.displayFlush(b.display)

	prevPopup := b.activePopup
	b.activePopup = pm
	b.runChromeLoop(&pm.done)
	if b.activePopup == pm {
		b.activePopup = prevPopup
	}
	pm.destroy()

	if pm.chosenID != 0 {
		if !parent.closed && parent.h != nil {
			parent.h.MenuItemClicked(pm.chosenID)
		} else if b.h != nil {
			b.h.MenuItemClicked(pm.chosenID)
		}
	}
}

func (pm *popupMenu) destroy() {
	if pm.surface == 0 {
		return
	}
	pm.b.destroyChrome(pm.surface, pm, pm.shm, pm.xdgPop, pm.xdgSurf)
	pm.xdgPop = 0
	pm.xdgSurf = 0
	pm.surface = 0
}

func (pm *popupMenu) abort() {
	pm.done = true
	pm.chosenID = 0
	pm.destroy()
}

func (pm *popupMenu) render() {
	if !pm.configured || pm.surface == 0 {
		return
	}
	face := chromeFace()
	pal := paletteFor(pm.dark)
	c := newBGRACanvas(pm.width, pm.height)
	c.fillRoundRect(0, 0, pm.width, pm.height, 8, pal.bg)
	c.strokeRoundRect(0, 0, pm.width, pm.height, 8, pal.border)

	for i, row := range pm.rows {
		if row.sep {
			c.fillRect(10, row.y+4, pm.width-20, 1, pal.separator)
			continue
		}
		if i == pm.hoverIdx && row.item.Enabled {
			c.fillRoundRect(4, row.y+1, pm.width-8, row.h-2, 5, pal.hover)
		}
		tc := pal.text
		if !row.item.Enabled {
			tc = pal.muted
		}
		if row.item.Checked {
			c.drawCircle(14, float64(row.y+row.h/2), 3, pal.accent)
		}
		c.drawText(face, 24, row.y+18, row.item.Label, tc)
		if row.item.Accelerator != "" {
			aw := measureText(face, row.item.Accelerator)
			c.drawText(face, pm.width-14-aw, row.y+18, row.item.Accelerator, pal.muted)
		}
	}

	pm.shm.present(pm.b.wl, pm.b.shm, pm.surface, c.pix, pm.width*4, pm.width, pm.height, false, nil)
	pm.b.wl.displayFlush(pm.b.display)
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
}

func (pm *popupMenu) onPointerLeave() {
	if pm.hoverIdx != -1 {
		pm.hoverIdx = -1
		pm.render()
	}
}

func (pm *popupMenu) onPointerButton(btn int, pressed bool, _, y float64) {
	if btn != 0 || pressed {
		return
	}
	pm.onPointerMove(0, y)
	if pm.hoverIdx >= 0 && pm.hoverIdx < len(pm.rows) {
		it := pm.rows[pm.hoverIdx].item
		if it != nil && it.Enabled {
			pm.chosenID = it.ID
			pm.done = true
		}
	}
}

func (pm *popupMenu) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	switch key {
	case driver.KeyEscape:
		pm.done = true
	case driver.KeyDown:
		for step := 1; step <= len(pm.rows); step++ {
			next := (pm.hoverIdx + step) % len(pm.rows)
			if !pm.rows[next].sep && pm.rows[next].item.Enabled {
				pm.hoverIdx = next
				pm.render()
				return
			}
		}
	case driver.KeyUp:
		for step := 1; step <= len(pm.rows); step++ {
			next := (pm.hoverIdx - step + len(pm.rows)) % len(pm.rows)
			if !pm.rows[next].sep && pm.rows[next].item.Enabled {
				pm.hoverIdx = next
				pm.render()
				return
			}
		}
	case driver.KeyEnter, driver.KeySpace:
		if pm.hoverIdx >= 0 && pm.hoverIdx < len(pm.rows) && pm.rows[pm.hoverIdx].item.Enabled {
			pm.chosenID = pm.rows[pm.hoverIdx].item.ID
			pm.done = true
		}
	}
}

// --- Modal MessageBox (xdg_toplevel + wl_shm) ---

type msgBoxButton struct {
	idx         int
	label       string
	x, y, w, h  int
	isDefault   bool
	destructive bool
}

type messageBox struct {
	b          *Backend
	opts       *driver.MessageBoxOptions
	surface    uintptr
	xdgSurf    uintptr
	xdgTop     uintptr
	decoration uintptr
	shm        *shmSwapchain

	width       int
	height      int
	msgLines    []string
	detailLines []string
	buttons     []msgBoxButton
	hoverBtn    int
	checkRect   image.Rectangle
	checked     bool
	configured  bool
	done        bool
	response    int
	dark        bool
}

func (b *Backend) showMessageBox(parent driver.Window, opts *driver.MessageBoxOptions, cb func(driver.MessageBoxResult, error)) {
	if opts == nil {
		cb(driver.MessageBoxResult{}, nil)
		return
	}
	if b.compositor == 0 || b.xdgWmBase == 0 || b.shm == 0 {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, driver.ErrUnsupported)
		return
	}

	buttons := opts.Buttons
	if len(buttons) == 0 {
		buttons = []string{"OK"}
	}
	mb := &messageBox{
		b:        b,
		opts:     opts,
		shm:      newShmSwapchain(),
		width:    420,
		height:   180,
		hoverBtn: -1,
		checked:  opts.CheckboxChecked,
		response: opts.CancelID,
		dark:     theme{b}.IsDark(),
	}
	face := chromeFace()

	// Ensure dialog is wide enough to hold all buttons without overflowing left.
	btnWidths := make([]int, len(buttons))
	totalBtnW := 40
	for i, lbl := range buttons {
		btnWidths[i] = max(measureText(face, lbl)+28, 76)
		totalBtnW += btnWidths[i]
		if i > 0 {
			totalBtnW += 10
		}
	}
	mb.width = max(mb.width, totalBtnW)

	msg := opts.Message
	if msg == "" {
		msg = opts.Title
	}
	textMaxW := mb.width - 48
	mb.msgLines = wrapTextLines(face, msg, textMaxW)
	mb.detailLines = wrapTextLines(face, opts.Detail, textMaxW)
	const lineH = 20
	contentH := 28 + max(len(mb.msgLines), 1)*lineH
	if len(mb.detailLines) > 0 {
		contentH += 10 + len(mb.detailLines)*lineH
	}
	if opts.CheckboxLabel != "" {
		contentH += 36
	}
	mb.height = max(140, contentH+68)

	// Layout buttons right-aligned along bottom bar.
	bx := mb.width - 20
	by := mb.height - 48
	for i := len(buttons) - 1; i >= 0; i-- {
		bw := btnWidths[i]
		bx -= bw
		mb.buttons = append(mb.buttons, msgBoxButton{
			idx:         i,
			label:       buttons[i],
			x:           bx,
			y:           by,
			w:           bw,
			h:           32,
			isDefault:   i == opts.DefaultID,
			destructive: slices.Contains(opts.DestructiveIDs, i),
		})
		bx -= 10
	}
	if opts.CheckboxLabel != "" {
		mb.checkRect = image.Rect(22, by-34, mb.width-22, by-10)
	}

	wl := b.wl
	mb.surface = wl.create(b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if mb.surface == 0 {
		cb(driver.MessageBoxResult{Response: opts.CancelID, CheckboxChecked: opts.CheckboxChecked}, errWayland("message box surface failed"))
		return
	}
	b.chromeSurfaces[mb.surface] = mb

	mb.xdgSurf = wl.create(b.xdgWmBase, 2 /* get_xdg_surface */, wl.ifaceXdgSurface, uint64(mb.surface))
	wl.listen(mb.xdgSurf, func(op uint32, a []uint64) {
		if op == 0 && len(a) > 0 {
			wl.call(mb.xdgSurf, 4 /* ack_configure */, a[0])
			mb.configured = true
			mb.render()
		}
	})

	mb.xdgTop = wl.create(mb.xdgSurf, 1 /* get_toplevel */, wl.ifaceXdgToplevel)
	title := opts.Title
	if title == "" {
		title = b.appName
	}
	wl.marshalStr(mb.xdgTop, 2 /* set_title */, title)
	wl.call(mb.xdgTop, 8 /* set_min_size */, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	wl.call(mb.xdgTop, 7 /* set_max_size */, int32Arg(int32(mb.width)), int32Arg(int32(mb.height)))
	if pw, ok := parent.(*window); ok && pw != nil && pw.xdgToplevel != 0 {
		wl.call(mb.xdgTop, 1 /* set_parent */, uint64(pw.xdgToplevel))
	}
	if b.decorationMgr != 0 {
		mb.decoration = wl.create(b.decorationMgr, 1 /* get_toplevel_decoration */, wl.ifaceXdgToplevelDecoration, uint64(mb.xdgTop))
		wl.call(mb.decoration, 1 /* set_mode */, xdgDecorationServerSide)
	}
	wl.listen(mb.xdgTop, func(op uint32, _ []uint64) {
		if op == 1 { // close
			mb.response = opts.CancelID
			mb.done = true
		}
	})

	wl.commit(mb.surface)
	wl.displayFlush(b.display)

	b.runChromeLoop(&mb.done)
	b.destroyChrome(mb.surface, mb, mb.shm, mb.decoration, mb.xdgTop, mb.xdgSurf)

	cb(driver.MessageBoxResult{
		Response:        mb.response,
		CheckboxChecked: mb.checked,
	}, nil)
}

func (mb *messageBox) render() {
	if !mb.configured || mb.surface == 0 {
		return
	}
	face := chromeFace()
	pal := paletteFor(mb.dark)
	c := newBGRACanvas(mb.width, mb.height)
	c.fillRect(0, 0, mb.width, mb.height, pal.bg)

	const lineH = 20
	y := 40
	for _, line := range mb.msgLines {
		c.drawText(face, 24, y, line, pal.text)
		y += lineH
	}
	if len(mb.detailLines) > 0 {
		y += 8
		for _, line := range mb.detailLines {
			c.drawText(face, 24, y, line, pal.muted)
			y += lineH
		}
	}
	if mb.opts.CheckboxLabel != "" {
		bx, by := mb.checkRect.Min.X, mb.checkRect.Min.Y+3
		c.fillRoundRect(bx, by, 16, 16, 3, pal.surface)
		c.strokeRoundRect(bx, by, 16, 16, 3, pal.border)
		if mb.checked {
			c.fillRoundRect(bx+3, by+3, 10, 10, 2, pal.accent)
		}
		c.drawText(face, bx+24, by+13, mb.opts.CheckboxLabel, pal.text)
	}

	for i, btn := range mb.buttons {
		bg := pal.surface
		fg := pal.text
		switch {
		case btn.destructive:
			bg = pal.destructive
			fg = pal.accentText
		case btn.isDefault:
			bg = pal.accent
			fg = pal.accentText
		case i == mb.hoverBtn:
			bg = pal.hover
		}
		c.fillRoundRect(btn.x, btn.y, btn.w, btn.h, 6, bg)
		if !btn.isDefault && !btn.destructive {
			c.strokeRoundRect(btn.x, btn.y, btn.w, btn.h, 6, pal.border)
		}
		tw := measureText(face, btn.label)
		c.drawText(face, btn.x+(btn.w-tw)/2, btn.y+21, btn.label, fg)
	}

	mb.shm.present(mb.b.wl, mb.b.shm, mb.surface, c.pix, mb.width*4, mb.width, mb.height, true, nil)
	mb.b.wl.displayFlush(mb.b.display)
}

func (mb *messageBox) onPointerMove(x, y float64) {
	xi, yi := int(x), int(y)
	hover := -1
	for i, btn := range mb.buttons {
		if xi >= btn.x && xi < btn.x+btn.w && yi >= btn.y && yi < btn.y+btn.h {
			hover = i
			break
		}
	}
	if hover != mb.hoverBtn {
		mb.hoverBtn = hover
		mb.render()
	}
}

func (mb *messageBox) onPointerLeave() {
	if mb.hoverBtn != -1 {
		mb.hoverBtn = -1
		mb.render()
	}
}

func (mb *messageBox) onPointerButton(btn int, pressed bool, x, y float64) {
	if btn != 0 || pressed {
		return
	}
	xi, yi := int(x), int(y)
	if mb.opts.CheckboxLabel != "" && image.Pt(xi, yi).In(mb.checkRect) {
		mb.checked = !mb.checked
		mb.render()
		return
	}
	for _, b := range mb.buttons {
		if xi >= b.x && xi < b.x+b.w && yi >= b.y && yi < b.y+b.h {
			mb.response = b.idx
			mb.done = true
			return
		}
	}
}

func (mb *messageBox) onKey(key driver.Key, pressed bool) {
	if !pressed {
		return
	}
	switch key {
	case driver.KeyEscape:
		mb.response = mb.opts.CancelID
		mb.done = true
	case driver.KeyEnter:
		if mb.opts.DefaultID >= 0 && mb.opts.DefaultID < len(mb.buttons) {
			mb.response = mb.opts.DefaultID
		} else {
			mb.response = 0
		}
		mb.done = true
	case driver.KeySpace:
		if mb.opts.CheckboxLabel != "" {
			mb.checked = !mb.checked
			mb.render()
		}
	}
}

// --- Hidden TitleBar Window Controls Overlay (wl_subsurface) ---

func isTilingDesktop() bool {
	d := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + ":" + os.Getenv("XDG_SESSION_DESKTOP"))
	for _, wm := range []string{"niri", "hyprland", "sway", "river", "i3", "bspwm", "dwm", "awesome"} {
		if strings.Contains(d, wm) {
			return true
		}
	}
	return false
}

type windowButtonsOverlay struct {
	w           *window
	surface     uintptr
	subsurface  uintptr
	shm         *shmSwapchain
	buttons     []string
	leading     bool
	width       int
	height      int
	hoverIdx    int
	themeSource string
}

func resolveWindowButtons(b *Backend) (buttons []string, leading bool) {
	lead, trail := b.WindowButtons()
	switch {
	case len(trail) > 0:
		return trail, false
	case len(lead) > 0:
		return lead, true
	default:
		return nil, false
	}
}

func (w *window) initTitleBarControls() {
	if w.opts == nil || w.opts.HideWindowButtons || w.opts.Frameless || w.opts.Flyout != nil || w.opts.Panel {
		return
	}
	if w.opts.TitleBarStyle != "hidden" && w.opts.TitleBarStyle != "hiddenInset" {
		return
	}
	if isTilingDesktop() || w.b.subcompositor == 0 || w.b.shm == 0 {
		return
	}
	btns, isLeading := resolveWindowButtons(w.b)
	if len(btns) == 0 {
		return
	}

	h := w.opts.TitleBarHeight
	if h <= 0 {
		h = 34
	}
	const btnStep = 30
	bw := len(btns)*btnStep + 12

	wl := w.b.wl
	surf := wl.create(w.b.compositor, 0 /* create_surface */, wl.ifaceSurface)
	if surf == 0 {
		return
	}
	sub := wl.create(w.b.subcompositor, 1 /* get_subsurface */, wl.ifaceSubsurface, uint64(surf), uint64(w.surface))
	if sub == 0 {
		wl.marshalDestroy(surf, 0)
		return
	}
	wl.call(sub, 5 /* set_desync */)

	ov := &windowButtonsOverlay{
		w:          w,
		surface:    surf,
		subsurface: sub,
		shm:        newShmSwapchain(),
		buttons:    btns,
		leading:    isLeading,
		width:      bw,
		height:     h,
		hoverIdx:   -1,
	}
	w.controls = ov
	w.b.chromeSurfaces[surf] = ov
	ov.reposition()
	ov.render()
}

func (ov *windowButtonsOverlay) reposition() {
	if ov == nil || ov.subsurface == 0 {
		return
	}
	x := 0
	if !ov.leading {
		x = max(ov.w.width-ov.width, 0)
	}
	ov.w.b.wl.call(ov.subsurface, 1 /* set_position */, int32Arg(int32(x)), 0)
}

func (ov *windowButtonsOverlay) setVisible(visible bool) {
	if ov == nil || ov.surface == 0 {
		return
	}
	if visible {
		ov.render()
		return
	}
	ov.w.b.wl.unmap(ov.w.b.display, ov.surface)
}

func (ov *windowButtonsOverlay) reloadLayout() {
	if ov == nil || ov.w == nil {
		return
	}
	ov.buttons, ov.leading = resolveWindowButtons(ov.w.b)
	if len(ov.buttons) == 0 {
		ov.width = 0
		ov.hoverIdx = -1
		ov.setVisible(false)
		return
	}
	ov.width = len(ov.buttons)*30 + 12
	ov.hoverIdx = -1
	ov.reposition()
	ov.render()
}

func (ov *windowButtonsOverlay) buttonEnabled(kind string) bool {
	if ov == nil || ov.w == nil {
		return false
	}
	switch kind {
	case "minimize":
		return ov.w.minimizable
	case "maximize":
		return ov.w.maximizable && ov.w.resizable
	case "close":
		return ov.w.closable
	default:
		return false
	}
}

func (ov *windowButtonsOverlay) render() {
	if ov == nil || ov.surface == 0 || ov.w.fullscreen || len(ov.buttons) == 0 {
		return
	}
	dark := theme{ov.w.b}.IsDark()
	switch ov.themeSource {
	case "light":
		dark = false
	case "dark":
		dark = true
	}
	pal := paletteFor(dark)
	c := newBGRACanvas(ov.width, ov.height)
	cy := float64(ov.height) / 2.0
	for i, kind := range ov.buttons {
		cx := float64(6 + i*30 + 15)
		enabled := ov.buttonEnabled(kind)
		if enabled && i == ov.hoverIdx {
			bg := pal.hover
			if kind == "close" {
				bg = pal.destructive
			}
			c.drawCircle(cx, cy, 11, bg)
		}
		ic := pal.text
		if !enabled {
			ic = pal.muted
		} else if i == ov.hoverIdx && kind == "close" {
			ic = pal.accentText
		}
		ix, iy := int(cx), int(cy)
		switch kind {
		case "minimize":
			c.fillRect(ix-4, iy+1, 9, 1, ic)
		case "maximize":
			c.strokeRoundRect(ix-4, iy-4, 9, 9, 1, ic)
		case "close":
			c.drawLine(ix-4, iy-4, ix+4, iy+4, ic)
			c.drawLine(ix+4, iy-4, ix-4, iy+4, ic)
		}
	}
	ov.shm.present(ov.w.b.wl, ov.w.b.shm, ov.surface, c.pix, ov.width*4, ov.width, ov.height, false, nil)
	ov.w.b.wl.displayFlush(ov.w.b.display)
}

func (ov *windowButtonsOverlay) destroy() {
	if ov == nil {
		return
	}
	ov.w.b.destroyChrome(ov.surface, ov, ov.shm, ov.subsurface)
	ov.subsurface = 0
	ov.surface = 0
}

func (ov *windowButtonsOverlay) buttonAt(x float64) int {
	if x < 6 {
		return -1
	}
	idx := int(x-6) / 30
	if idx < 0 || idx >= len(ov.buttons) {
		return -1
	}
	return idx
}

func (ov *windowButtonsOverlay) onPointerMove(x, _ float64) {
	idx := ov.buttonAt(x)
	if idx >= 0 && !ov.buttonEnabled(ov.buttons[idx]) {
		idx = -1
	}
	if idx != ov.hoverIdx {
		ov.hoverIdx = idx
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerLeave() {
	if ov.hoverIdx != -1 {
		ov.hoverIdx = -1
		ov.render()
	}
}

func (ov *windowButtonsOverlay) onPointerButton(btn int, pressed bool, x, _ float64) {
	if btn != 0 || pressed {
		return
	}
	idx := ov.buttonAt(x)
	if idx < 0 || !ov.buttonEnabled(ov.buttons[idx]) {
		return
	}
	switch ov.buttons[idx] {
	case "minimize":
		ov.w.Minimize()
	case "maximize":
		if ov.w.maximized {
			ov.w.Unmaximize()
		} else {
			ov.w.Maximize()
		}
	case "close":
		if ov.w.h == nil || ov.w.h.ShouldClose() {
			ov.w.Close()
		}
	}
}

func (*windowButtonsOverlay) onKey(driver.Key, bool) {}
