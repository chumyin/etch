package host

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
)

const (
	diffMergeGapDIP = 10
	maxDiffBoxes    = 16
	fnvOffset64     = 14695981039346656037
	fnvPrime64      = 1099511628211
)

// DiffBox highlights a DIP region that changed, was added, or was removed across reload.
type DiffBox struct {
	Rect image.Rectangle
	Kind string // "added", "removed", "modified"
}

type scenePrimSig struct {
	hash uint64
	rect image.Rectangle
}

func sceneDIPViewport(sc *scene.GPUScene) image.Rectangle {
	if sc == nil || sc.LayoutWidth <= 0 || sc.LayoutHeight <= 0 {
		return image.Rectangle{}
	}
	w := max(int(math.Ceil(float64(sc.LayoutWidth))), 1)
	h := max(int(math.Ceil(float64(sc.LayoutHeight))), 1)
	return image.Rect(0, 0, w, h)
}

func snapshotSceneSigs(sc *scene.GPUScene) []scenePrimSig {
	if sc == nil || len(sc.Items) == 0 {
		return nil
	}
	vp := sceneDIPViewport(sc)
	if vp.Empty() {
		return nil
	}
	out := make([]scenePrimSig, 0, len(sc.Items))
	for i := range sc.Items {
		it := &sc.Items[i]
		rect := worldItemRect(sc, i, it, vp)
		if rect.Empty() {
			continue
		}
		h := uint64(fnvOffset64)
		kind, aux, auxFlags := scene.UnpackItemKind(it.Kind)
		h = fnvU32(h, uint32(kind))
		h = fnvU32(h, uint32(aux))
		h = fnvU32(h, uint32(auxFlags))
		h = fnvU32(h, uint32(rect.Min.X))
		h = fnvU32(h, uint32(rect.Min.Y))
		h = fnvU32(h, uint32(rect.Max.X))
		h = fnvU32(h, uint32(rect.Max.Y))
		h = fnvF32Slice(h, it.Color0[:])
		h = fnvF32Slice(h, it.Param[:])
		h = fnvF32(h, it.Extra0)
		h = fnvU32(h, uint32(it.ClipIdx))

		if kind == scene.KindGlyphRun {
			start := math.Float32bits(it.Param[0])
			cnt := math.Float32bits(it.Param[1])
			h = fnvU32(h, cnt)
			if uint64(start)+uint64(cnt) <= uint64(len(sc.Glyphs)) {
				end := min(int(start+cnt), len(sc.Glyphs))
				for g := int(start); g < end; g++ {
					gl := sc.Glyphs[g]
					h = fnvU32(h, uint32(uint16(gl.DXQ4))|(uint32(uint16(gl.DYQ4))<<16))
					if int(gl.MetricIdx) < len(sc.GlyphMetrics) {
						gm := sc.GlyphMetrics[gl.MetricIdx]
						h = fnvU32(h, math.Float32bits(gm.W))
						h = fnvU32(h, math.Float32bits(gm.H))
					}
				}
			}
		}
		out = append(out, scenePrimSig{hash: h, rect: rect})
	}
	return out
}

func worldItemRect(sc *scene.GPUScene, idx int, it *scene.Item, vp image.Rectangle) image.Rectangle {
	xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
	var lr geom.RectF
	if idx < len(sc.Bounds) && sc.Bounds[idx].LX1 > sc.Bounds[idx].LX0 && sc.Bounds[idx].LY1 > sc.Bounds[idx].LY0 {
		cb := sc.Bounds[idx]
		lr = geom.RectF{X: float64(cb.LX0), Y: float64(cb.LY0), W: float64(cb.LX1 - cb.LX0), H: float64(cb.LY1 - cb.LY0)}
	} else {
		lr = geom.RectF{X: float64(it.Geom[0]), Y: float64(it.Geom[1]), W: float64(it.Geom[2]), H: float64(it.Geom[3])}
	}
	if lr.W <= 0 || lr.H <= 0 {
		return image.Rectangle{}
	}
	sr := lr
	if int(xfIdx) < len(sc.Transforms) {
		p, ok := scene.ProjectRectH(sc.Transforms[xfIdx], lr)
		if !ok {
			return image.Rectangle{}
		}
		sr = p
	}
	r := image.Rect(
		int(math.Floor(sr.X)),
		int(math.Floor(sr.Y)),
		int(math.Ceil(sr.X+sr.W)),
		int(math.Ceil(sr.Y+sr.H)),
	)
	return r.Intersect(vp)
}

func computeSceneDiffBoxes(prev, curr []scenePrimSig) []DiffBox {
	if len(prev) == 0 && len(curr) == 0 {
		return nil
	}
	prevCounts := make(map[uint64]int, len(prev))
	for _, s := range prev {
		prevCounts[s.hash]++
	}
	currCounts := make(map[uint64]int, len(curr))
	for _, s := range curr {
		currCounts[s.hash]++
	}

	var added, removed []image.Rectangle
	remPrev := make(map[uint64]int, len(prevCounts))
	for _, s := range curr {
		if remPrev[s.hash] < prevCounts[s.hash] {
			remPrev[s.hash]++
			continue
		}
		added = append(added, s.rect)
	}
	remCurr := make(map[uint64]int, len(currCounts))
	for _, s := range prev {
		if remCurr[s.hash] < currCounts[s.hash] {
			remCurr[s.hash]++
			continue
		}
		removed = append(removed, s.rect)
	}

	if len(added) == 0 && len(removed) == 0 {
		return nil
	}

	usedRemoved := make([]bool, len(removed))
	var out []DiffBox
	for _, a := range added {
		kind := "added"
		rect := a
		for i, rm := range removed {
			if !usedRemoved[i] && rectsOverlapOrNear(a, rm, diffMergeGapDIP) {
				usedRemoved[i] = true
				kind = "modified"
				rect = rect.Union(rm)
				break
			}
		}
		out = append(out, DiffBox{Rect: rect, Kind: kind})
	}
	for i, rm := range removed {
		if !usedRemoved[i] {
			out = append(out, DiffBox{Rect: rm, Kind: "removed"})
		}
	}
	return mergeDiffBoxes(out)
}

func rectsOverlapOrNear(a, b image.Rectangle, gap int) bool {
	if a.Empty() || b.Empty() {
		return false
	}
	return a.Min.X-gap <= b.Max.X && b.Min.X-gap <= a.Max.X &&
		a.Min.Y-gap <= b.Max.Y && b.Min.Y-gap <= a.Max.Y
}

func mergeDiffBoxes(boxes []DiffBox) []DiffBox {
	if len(boxes) <= 1 {
		return boxes
	}
	out := make([]DiffBox, 0, len(boxes))
	for _, bx := range boxes {
		merged := false
		for i := range out {
			if out[i].Kind == bx.Kind && rectsOverlapOrNear(out[i].Rect, bx.Rect, diffMergeGapDIP) {
				out[i].Rect = out[i].Rect.Union(bx.Rect)
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, bx)
		}
	}
	if len(out) > maxDiffBoxes {
		out = out[:maxDiffBoxes]
	}
	return out
}

func fnvU32(h uint64, v uint32) uint64 {
	h ^= uint64(v & 0xFF)
	h *= fnvPrime64
	h ^= uint64((v >> 8) & 0xFF)
	h *= fnvPrime64
	h ^= uint64((v >> 16) & 0xFF)
	h *= fnvPrime64
	h ^= uint64((v >> 24) & 0xFF)
	return h * fnvPrime64
}

func fnvF32(h uint64, f float32) uint64 { return fnvU32(h, math.Float32bits(f)) }
func fnvF32Slice(h uint64, fs []float32) uint64 {
	for _, f := range fs {
		h = fnvF32(h, f)
	}
	return h
}
