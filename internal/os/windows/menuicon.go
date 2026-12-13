//go:build windows && (amd64 || arm64)

package windows

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"unsafe"

	xdraw "golang.org/x/image/draw"

	"github.com/ekesti/etch/internal/os/driver"
)

// The icons of menu items. Windows 11's popup menus, which Etch draws
// (menudraw.go), draw them in a column of their own, between the checks'
// and the labels, as WinUI's MenuFlyoutItem does; Windows 10's draw them
// as the item's bitmap (hbmpItem), a DIB section of premultiplied pixels,
// which themed menus draw with their alpha, where they draw checks.

const (
	miimBitmap     = 0x0080
	menuIconColumn = driver.MenuIconSize + 12 // the icon, and the gap after it
)

// menuImage holds premultiplied 0xAARRGGBB pixels (matching 32-bit Windows DIBs).
type menuImage struct {
	W, H int
	Px   []uint32
}

// iconPixels is what an icon is decoded to, once (MenuIcon.Native), with
// its scaled/tinted bitmaps cached by (box, tint).
type iconPixels struct {
	rgba  *image.RGBA
	sized map[iconKey]*menuImage
}

type iconKey struct {
	box  int32
	tint uint32 // 0xRRGGBB for a template icon; 1<<24 for none
}

const noTint = 1 << 24

// drawItemIcon draws an icon over an item's pixels (drawIcon), a template
// one in the color tint.
func drawItemIcon(px []uint32, stride int32, ic *driver.MenuIcon, x, y, box int32, tint uint32, opacity float64) {
	if img := iconAt(ic, box, tint); img != nil {
		drawIcon(px, stride, img, x, y, box, opacity)
	}
}

// iconAt returns the pixels of an icon fit to a box of box pixels, a
// template one in the color tint (0xRRGGBB), or nil for an image that
// cannot be decoded.
func iconAt(ic *driver.MenuIcon, box int32, tint uint32) *menuImage {
	p, _ := ic.Native(func() any {
		src, err := png.Decode(bytes.NewReader(ic.PNG))
		if err != nil {
			return nil
		}
		b := src.Bounds()
		rgba, ok := src.(*image.RGBA)
		if !ok || b.Min.X != 0 || b.Min.Y != 0 {
			rgba = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
		}
		return &iconPixels{rgba: rgba, sized: map[iconKey]*menuImage{}}
	}).(*iconPixels)
	if p == nil || box <= 0 {
		return nil
	}
	if !ic.Template {
		tint = noTint
	}
	k := iconKey{box, tint}
	if img := p.sized[k]; img != nil {
		return img
	}
	sb := p.rgba.Bounds()
	w, h := driver.FitIcon(sb.Dx(), sb.Dy(), int(box))
	scaled := p.rgba
	if w != sb.Dx() || h != sb.Dy() {
		scaled = image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.BiLinear.Scale(scaled, scaled.Bounds(), p.rgba, sb, xdraw.Src, nil)
	}
	img := menuImageFromRGBA(scaled, tint)
	p.sized[k] = img
	return img
}

func menuImageFromRGBA(rgba *image.RGBA, tint uint32) *menuImage {
	w, h := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	out := &menuImage{W: w, H: h, Px: make([]uint32, w*h)}
	cr, cg, cb := tint>>16&0xFF, tint>>8&0xFF, tint&0xFF
	for y := range h {
		row := rgba.Pix[y*rgba.Stride:]
		dst := out.Px[y*w:]
		for x := range w {
			r, g, b, a := uint32(row[4*x]), uint32(row[4*x+1]), uint32(row[4*x+2]), uint32(row[4*x+3])
			if tint != noTint {
				r = (cr*a + 127) / 255
				g = (cg*a + 127) / 255
				b = (cb*a + 127) / 255
			}
			dst[x] = a<<24 | r<<16 | g<<8 | b
		}
	}
	return out
}

// drawIcon draws an icon's pixels over those of an opaque bitmap of width
// stride, centered in the box of box pixels at x, y, at an opacity.
func drawIcon(px []uint32, stride int32, img *menuImage, x, y, box int32, opacity float64) {
	x += (box - int32(img.W)) / 2
	y += (box - int32(img.H)) / 2
	height := int32(len(px)) / stride
	for sy := range int32(img.H) {
		dy := y + sy
		if dy < 0 || dy >= height {
			continue
		}
		for sx := range int32(img.W) {
			dx := x + sx
			if dx < 0 || dx >= stride {
				continue
			}
			if p := img.Px[int(sy)*img.W+int(sx)]; p>>24 != 0 {
				px[dy*stride+dx] = overOpaquePixel(p, px[dy*stride+dx], opacity)
			}
		}
	}
}

func overOpaquePixel(src, dst uint32, opacity float64) uint32 {
	a := float64(src>>24) / 255 * opacity
	mix := func(shift uint) uint32 {
		s, d := float64(src>>shift&0xFF)*opacity, float64(dst>>shift&0xFF)
		v := s + d*(1-a)
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255 << shift
		}
		return uint32(v+0.5) << shift
	}
	return mix(16) | mix(8) | mix(0)
}

// iconBitmap makes the bitmap of an item of Windows 10's menus: a 32-bit
// DIB section of the icon's premultiplied pixels, top-down, which the
// menu's owner frees (menuTable.drop).
func iconBitmap(ic *driver.MenuIcon, dpi int, tint uint32) uintptr {
	img := iconAt(ic, toPx(driver.MenuIconSize, dpi), tint)
	if img == nil || img.W == 0 {
		return 0
	}
	hdr := bitmapInfoHeader{Width: int32(img.W), Height: -int32(img.H), Planes: 1, BitCount: 32}
	hdr.Size = uint32(unsafe.Sizeof(hdr))
	var bits uintptr
	bmp, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == 0 {
		return 0
	}
	copy(unsafe.Slice((*uint32)(native(bits)), len(img.Px)), img.Px)
	return bmp
}

// menuTextColor is the color, 0xRRGGBB, of the text of Windows 10's menus,
// which template icons take.
func (b *Backend) menuTextColor() uint32 {
	if b.isDark() && !highContrastOn() {
		return 0xFFFFFF
	}
	return dibColor(sysColor(colorMenuText))
}

// setItemBitmap gives the item at pos of menu (by position) or of command
// cmd the bitmap bmp, 0 for none.
func setItemBitmap(menu uintptr, item uint32, byPosition bool, bmp uintptr) {
	mi := menuItemInfo{Mask: miimBitmap, BmpItem: bmp}
	mi.Size = uint32(unsafe.Sizeof(mi))
	pos := uintptr(0)
	if byPosition {
		pos = 1
	}
	procSetMenuItemInfoW.Call(menu, uintptr(item), pos, uintptr(unsafe.Pointer(&mi)))
}

// addBitmap makes the bitmap of an icon for a menu of owner, which frees it
// as it drops its items.
func (t *menuTable) addBitmap(owner int, ic *driver.MenuIcon, dpi int, tint uint32) uintptr {
	bmp := iconBitmap(ic, dpi, tint)
	if bmp != 0 {
		if t.bitmaps == nil {
			t.bitmaps = map[uintptr]int{}
		}
		t.bitmaps[bmp] = owner
	}
	return bmp
}

// freeBitmap frees a bitmap addBitmap made.
func (t *menuTable) freeBitmap(bmp uintptr) {
	if _, ok := t.bitmaps[bmp]; ok {
		delete(t.bitmaps, bmp)
		procDeleteObject.Call(bmp)
	}
}

// retintMenuIcons re-tints cached Windows 10 template menu icon HBITMAPs
// when the theme or High Contrast mode changes.
func (b *Backend) retintMenuIcons() {
	if fluentMenus() {
		return
	}
	tint := b.menuTextColor()
	for cmd, e := range b.menus.entries {
		if e.look != nil || e.dpi == 0 || e.icon == nil || !e.icon.Template {
			continue
		}
		b.menus.freeBitmap(e.bmp)
		e.bmp = b.menus.addBitmap(e.owner, e.icon, e.dpi, tint)
		setItemBitmap(e.menu, uint32(cmd), false, e.bmp)
	}
	for _, si := range b.menus.subIcons {
		if si.dpi == 0 || si.icon == nil || !si.icon.Template {
			continue
		}
		b.menus.freeBitmap(si.bmp)
		si.bmp = b.menus.addBitmap(si.owner, si.icon, si.dpi, tint)
		setItemBitmap(si.menu, si.pos, true, si.bmp)
	}
}

// iconColumn gives the items Etch draws of a menu, which had no icon, a
// column for icons, as one gets one: set again, Windows measures them
// again.
func (t *menuTable) iconColumn(menu uintptr) {
	for key, l := range t.looks {
		if l.menu == menu && !l.icons {
			l.icons = true
			ownerDraw(menu, l.pos, l.ftype(), key)
		}
	}
}
