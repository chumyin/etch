package software

import (
)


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

