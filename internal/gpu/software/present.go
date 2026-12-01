package software

import (
	"encoding/binary"
	"image"

	"github.com/ekesti/etch/internal/platform"
)

// Present converts damaged regions (or full buffer) to premultiplied BGRA8 and
// presents to the configured RenderHost via DamageHost when supported or PresentPixels.
func (r *Renderer) Present() error {
	host := r.host
	if host == nil || r.width <= 0 || r.height <= 0 || len(r.buf) == 0 {
		return nil
	}
	if !r.hasRendered || len(r.dirtyRects) == 0 {
		return nil
	}
	need := r.width * r.height * 4
	if cap(r.presentBuf) < need || cap(r.presentBuf) > need*2 {
		r.presentBuf = make([]byte, need)
		r.presentValid = false
	} else {
		r.presentBuf = r.presentBuf[:need]
	}

	stride := r.width * 4
	if !r.presentValid && r.width > 0 && r.height > 0 && len(r.buf) >= need {
		rgbaToBGRAMRect(r.presentBuf, r.buf, stride, image.Rect(0, 0, r.width, r.height))
		r.presentValid = true
	} else {
		for _, dr := range r.dirtyRects {
			rgbaToBGRAMRect(r.presentBuf, r.buf, stride, dr)
		}
	}

	if dh, ok := host.(platform.DamageHost); ok && host.Caps().Has(platform.CapNativeDamage) {
		dh.PresentDamage(r.presentBuf, stride, r.width, r.height, r.dirtyRects)
	} else {
		host.PresentPixels(r.presentBuf, stride, r.width, r.height)
	}
	if !r.firstPresented {
		r.firstPresented = true
		host.FirstFrame()
	}
	r.dirtyRects = r.dirtyRects[:0]
	return nil
}

// Readback copies the canonical premultiplied RGBA8 framebuffer into dst and
// returns stride, width, height, ok.
func (r *Renderer) Readback(dst []byte) (stride, width, height int, ok bool) {
	if r.width <= 0 || r.height <= 0 || len(r.buf) < r.width*r.height*4 {
		return 0, 0, 0, false
	}
	stride = r.width * 4
	need := stride * r.height
	if len(dst) < need {
		return stride, r.width, r.height, false
	}
	copy(dst[:need], r.buf[:need])
	return stride, r.width, r.height, true
}

// Pixels returns a read-only view of the internal canonical premultiplied RGBA8 buffer.
func (r *Renderer) Pixels() []byte {
	return r.buf
}

func clearTargetRectRGBA(t *renderTarget, r image.Rectangle) {
	rowBytes := r.Dx() * 4
	if rowBytes <= 0 || r.Dy() <= 0 {
		return
	}
	if rowBytes == t.stride && r.Min.X == t.originX {
		off := (r.Min.Y - t.originY) * t.stride
		clear(t.buf[off : off+r.Dy()*t.stride])
		return
	}
	xOff := (r.Min.X - t.originX) * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := (y-t.originY)*t.stride + xOff
		clear(t.buf[off : off+rowBytes])
	}
}

func rgbaToBGRAMRect(dstBGRA, srcRGBA []byte, stride int, r image.Rectangle) {
	nPx := r.Dx()
	if nPx <= 0 || r.Dy() <= 0 {
		return
	}
	rowBytes := nPx * 4
	xOff := r.Min.X * 4
	const maskGA = uint64(0xFF00FF00FF00FF00)
	const maskR = uint64(0x000000FF000000FF)
	const maskB = uint64(0x00FF000000FF0000)

	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := y*stride + xOff
		srcRow := srcRGBA[off : off+rowBytes]
		dstRow := dstBGRA[off : off+rowBytes]
		_ = srcRow[rowBytes-1]
		_ = dstRow[rowBytes-1]
		i := 0
		for ; i+8 <= rowBytes; i += 8 {
			v := binary.LittleEndian.Uint64(srcRow[i:])
			swizzled := (v & maskGA) | ((v & maskR) << 16) | ((v & maskB) >> 16)
			binary.LittleEndian.PutUint64(dstRow[i:], swizzled)
		}
		if i < rowBytes {
			s0, s1, s2, s3 := srcRow[i+0], srcRow[i+1], srcRow[i+2], srcRow[i+3]
			dstRow[i+0] = s2
			dstRow[i+1] = s1
			dstRow[i+2] = s0
			dstRow[i+3] = s3
		}
	}
}
