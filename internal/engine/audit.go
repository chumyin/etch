package engine

import (
	"fmt"
	"image"

	"github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/backend"
	"github.com/ekesti/etch/internal/scene"
)

// RenderSceneOffscreen compiles and renders sc cleanly from scratch on pref
// ("software", "metal", "vulkan") and returns tightly packed premultiplied RGBA8 pixels.
func RenderSceneOffscreen(pref string, sc *scene.Scene, res gpu.Resources, width, height int, scale float32) ([]byte, error) {
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	if scale <= 0 {
		scale = 1
	}
	if pref == "" {
		pref = "software"
	}
	r, err := backend.OpenOffscreen(pref, width, height, scale)
	if err != nil {
		return nil, fmt.Errorf("audit open offscreen %q: %w", pref, err)
	}
	defer r.Destroy()

	plan := sc.Compile(image.Rect(0, 0, width, height), scale, 0)
	if _, err := r.Render(plan, res); err != nil {
		return nil, fmt.Errorf("audit render %q: %w", pref, err)
	}
	rr, ok := r.(gpu.ReadbackRenderer)
	if !ok {
		return nil, fmt.Errorf("audit renderer %q does not implement ReadbackRenderer", pref)
	}
	buf := make([]byte, width*height*4)
	stride, rw, rh, readOK := rr.Readback(buf)
	if !readOK && stride > width*4 && rw == width && rh == height {
		buf = make([]byte, stride*rh)
		stride, rw, rh, readOK = rr.Readback(buf)
	}
	if !readOK || rw != width || rh != height || stride < rw*4 || len(buf) < (rh-1)*stride+rw*4 {
		return nil, fmt.Errorf("audit readback %q = (%d,%d,%d,%v,buf=%d)", pref, stride, rw, rh, readOK, len(buf))
	}
	if stride == width*4 {
		return buf[:width*height*4], nil
	}
	out := make([]byte, width*height*4)
	for y := range height {
		copy(out[y*width*4:(y+1)*width*4], buf[y*stride:y*stride+width*4])
	}
	return out, nil
}

// ComparePixels compares two tightly packed RGBA8 buffers pixel-by-pixel,
// failing when any channel delta exceeds maxDelta.
func ComparePixels(label string, got, want []byte, width, height, maxDelta int) error {
	wantLen := width * height * 4
	if len(got) != wantLen || len(want) != wantLen {
		return fmt.Errorf("%s: buffer size mismatch got=%d want=%d expected=%d", label, len(got), len(want), wantLen)
	}
	var worstDelta, worstIdx, over int
	for i := range want {
		d := int(got[i]) - int(want[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			over++
		}
		if d > worstDelta {
			worstDelta = d
			worstIdx = i
		}
	}
	if worstDelta > maxDelta {
		px := worstIdx / 4
		x, y := px%width, px/width
		return fmt.Errorf("%s: maxDelta=%d exceeds %d at (%d,%d) over=%d got=%v want=%v",
			label, worstDelta, maxDelta, x, y, over,
			got[px*4:px*4+4], want[px*4:px*4+4])
	}
	return nil
}
