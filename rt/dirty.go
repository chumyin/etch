package rt

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const dirtyRingLen = 4

// DirtyGrid tracks tight per-frame damage bounding rects across physical swapchain BufferAge.
// Zero heap allocations per frame.
type DirtyGrid struct {
	bounds         [dirtyRingLen]geom.RectF
	hasRect        [dirtyRingLen]bool
	fullFrame      [dirtyRingLen]bool
	ringCursor     int
	pendingBound   geom.RectF
	pendingHasRect bool
	pendingAll     bool
	vpW, vpH       float32
}

// MarkFull marks the entire viewport dirty for the current frame.
func (g *DirtyGrid) MarkFull() { g.pendingAll = true }

// Resize invalidates prior damage history when viewport dimensions change.
func (g *DirtyGrid) Resize(w, h float32) {
	if w != g.vpW || h != g.vpH {
		g.vpW, g.vpH = w, h
		g.pendingAll = true
		g.pendingHasRect = false
		g.pendingBound = geom.RectF{}
		for i := range g.fullFrame {
			g.fullFrame[i] = true
			g.hasRect[i] = false
			g.bounds[i] = geom.RectF{}
		}
	}
}

func unionDamageRect(a, b geom.RectF) geom.RectF {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// MarkRect marks 1px-inflated viewport-clamped damage into the frame's tight union rect.
func (g *DirtyGrid) MarkRect(r geom.RectF) {
	if g.pendingAll || r.W <= 0 || r.H <= 0 || g.vpW <= 0 || g.vpH <= 0 {
		return
	}
	rx0, ry0 := max(r.X-1, 0), max(r.Y-1, 0)
	rx1, ry1 := min(r.X+r.W+1, float64(g.vpW)), min(r.Y+r.H+1, float64(g.vpH))
	if rx1 <= rx0 || ry1 <= ry0 {
		return
	}
	cr := geom.RectF{X: rx0, Y: ry0, W: rx1 - rx0, H: ry1 - ry0}
	if !g.pendingHasRect {
		g.pendingBound = cr
		g.pendingHasRect = true
	} else {
		g.pendingBound = unionDamageRect(g.pendingBound, cr)
	}
}

// CommitAndResolve commits current-frame damage into the history ring and resolves
// the single tight union rect required for a physical surface of bufferAge.
// Returns (rects, areaFrac, fullRedraw) with zero allocations.
func (g *DirtyGrid) CommitAndResolve(bufferAge uint32, dst []geom.RectF) (rects []geom.RectF, areaFrac float32, full bool) {
	dst = dst[:0]
	if g.vpW <= 0 || g.vpH <= 0 {
		g.pushPending()
		return dst, 1.0, true
	}

	g.pushPending()
	if bufferAge == 0 || bufferAge > dirtyRingLen {
		return dst, 1.0, true
	}

	var u geom.RectF
	hasU := false
	for age := uint32(0); age < bufferAge; age++ {
		slot := (g.ringCursor - int(age) + dirtyRingLen*2) % dirtyRingLen
		if g.fullFrame[slot] {
			return dst, 1.0, true
		}
		if g.hasRect[slot] {
			if !hasU {
				u = g.bounds[slot]
				hasU = true
			} else {
				u = unionDamageRect(u, g.bounds[slot])
			}
		}
	}

	if !hasU || u.W <= 0 || u.H <= 0 {
		return dst, 0, false
	}
	areaFrac = float32((u.W * u.H) / (float64(g.vpW) * float64(g.vpH)))
	if areaFrac >= 0.85 {
		return dst, 1.0, true
	}
	return append(dst, u), areaFrac, false
}

func (g *DirtyGrid) pushPending() {
	g.ringCursor = (g.ringCursor + 1) % dirtyRingLen
	g.fullFrame[g.ringCursor] = g.pendingAll
	g.hasRect[g.ringCursor] = !g.pendingAll && g.pendingHasRect
	if g.hasRect[g.ringCursor] {
		g.bounds[g.ringCursor] = g.pendingBound
	} else {
		g.bounds[g.ringCursor] = geom.RectF{}
	}
	g.pendingBound = geom.RectF{}
	g.pendingHasRect = false
	g.pendingAll = false
}

// SelectSceneCullMode selects CPU_DrawList vs GPU_Cull based on hardware Caps and dirty area.
func SelectSceneCullMode(caps gpu.Caps, sc *scene.GPUScene, areaFrac float32, hasActivePan bool) scene.CullMode {
	if sc == nil {
		return scene.CullCPU
	}
	cfg := scene.DefaultIMRThresholds()
	if caps.MemorylessStencil {
		cfg = scene.DefaultTBDRThresholds()
	}
	n := len(sc.Items)
	estVisible := int(float32(n) * max(areaFrac, 0.01))
	return scene.SelectCullMode(n, estVisible, areaFrac, hasActivePan, cfg)
}
