package host

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/atlas"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
)

const (
	diffMergeGapDIP = 10
	maxDiffBoxes    = 16
	fnvOffset64     = 14695981039346656037
	fnvPrime64      = 1099511628211
)

type primSig struct {
	hash uint64
	rect image.Rectangle
}

func planDIPViewport(plan *scene.FramePlan) image.Rectangle {
	if plan == nil || plan.Viewport.Empty() {
		return image.Rectangle{}
	}
	scale := plan.Scale
	if scale <= 0 {
		scale = 1
	}
	w := max(int(math.Ceil(float64(plan.Viewport.Dx())/float64(scale))), 1)
	h := max(int(math.Ceil(float64(plan.Viewport.Dy())/float64(scale))), 1)
	return image.Rect(0, 0, w, h)
}

func snapshotFramePrimitives(plan *scene.FramePlan, res gpu.Resources) []primSig {
	if plan == nil || len(plan.Primitives) == 0 {
		return nil
	}
	vpDIP := planDIPViewport(plan)
	if vpDIP.Empty() {
		return nil
	}
	if res.AtlasLocker != nil {
		res.AtlasLocker.Lock()
		defer res.AtlasLocker.Unlock()
	}

	out := make([]primSig, 0, len(plan.Primitives))
	for i := range plan.Primitives {
		p := &plan.Primitives[i]
		if int(p.LayerID) >= len(plan.Layers) {
			continue
		}
		layer := plan.Layers[p.LayerID]
		if !layer.Visible() || layer.Opacity <= 0 {
			continue
		}
		if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
			continue
		}
		rect := worldPrimitiveRect(layer, p.Bounds, vpDIP)
		if rect.Empty() {
			continue
		}

		h := uint64(fnvOffset64)
		h = fnvU32(h, uint32(p.Kind))
		h = fnvU32(h, uint32(p.Flags&^scene.PrimFlagSnapText))
		h = fnvU32(h, uint32(rect.Min.X))
		h = fnvU32(h, uint32(rect.Min.Y))
		h = fnvU32(h, uint32(rect.Max.X))
		h = fnvU32(h, uint32(rect.Max.Y))
		h = fnvU32(h, uint32(math.Round(float64(layer.Opacity)*1000)))

		switch {
		case p.Flags&scene.PrimFlagInlineColor != 0:
			h = fnvU32(h, p.InlineColor)
		case p.Flags&scene.PrimFlagGradient != 0:
			h = hashBrush(h, p.AuxID, plan.Brushes, plan.GradientStops)
		case p.ParamID != 0 && int(p.ParamID) < len(plan.Params):
			h = hashParam(h, plan.Params[p.ParamID])
		}
		if p.ExtraParamID != 0 && int(p.ExtraParamID) < len(plan.Params) {
			h = hashParam(h, plan.Params[p.ExtraParamID])
		}
		h = fnvF32Slice(h, p.Extra[:])

		switch p.Kind {
		case scene.PrimGlyph, scene.PrimClipMask:
			h = fnvU32(h, uint32(p.AtlasKind))
			// Ignore atlas slot origin UVOrRadii[0..1] because packing offsets shift across restarts.
			h = fnvF32(h, p.UVOrRadii[2])
			h = fnvF32(h, p.UVOrRadii[3])
			h = hashAtlasPatch(h, res.AtlasFor(p.AtlasKind), atlas.PageID(p.AuxID), p.UVOrRadii)
		case scene.PrimImage:
			h = fnvF32Slice(h, p.UVOrRadii[:])
			if res.Images != nil {
				if img, ok := res.Images.Get(p.AuxID, 0); ok {
					h = fnvU32(h, uint32(img.Format))
					h = fnvU32(h, uint32(img.Width))
					h = fnvU32(h, uint32(img.Height))
					h = fnvBytes(h, img.Pix)
				}
			}
		default:
			h = fnvU32(h, uint32(p.AtlasKind))
			h = fnvF32Slice(h, p.UVOrRadii[:])
		}

		out = append(out, primSig{hash: h, rect: rect})
	}
	return out
}

func diffFrameSnapshots(prev, cur []primSig, vpDIP image.Rectangle) []image.Rectangle {
	if len(prev) == 0 && len(cur) == 0 {
		return nil
	}
	prevCounts := make(map[uint64]int, len(prev))
	for _, s := range prev {
		prevCounts[s.hash]++
	}
	curCounts := make(map[uint64]int, len(cur))
	for _, s := range cur {
		curCounts[s.hash]++
	}

	var raw []image.Rectangle
	for _, s := range cur {
		if prevCounts[s.hash] > 0 {
			prevCounts[s.hash]--
			continue
		}
		raw = append(raw, s.rect)
	}
	for _, s := range prev {
		if curCounts[s.hash] > 0 {
			curCounts[s.hash]--
			continue
		}
		raw = append(raw, s.rect)
	}
	if len(raw) == 0 {
		return nil
	}
	return coalesceDiffRects(raw, vpDIP)
}

func coalesceDiffRects(raw []image.Rectangle, vpDIP image.Rectangle) []image.Rectangle {
	vpArea := vpDIP.Dx() * vpDIP.Dy()
	var small []image.Rectangle
	var large []image.Rectangle
	for _, r := range raw {
		exp := image.Rect(r.Min.X-2, r.Min.Y-2, r.Max.X+2, r.Max.Y+2).Intersect(vpDIP)
		if exp.Empty() {
			continue
		}
		if vpArea > 0 && exp.Dx()*exp.Dy()*100 >= vpArea*85 {
			large = append(large, exp)
		} else {
			small = append(small, exp)
		}
	}
	rects := small
	if len(rects) == 0 {
		rects = large
	}
	if len(rects) == 0 {
		return nil
	}

	// Merge nearby changed elements (e.g. consecutive glyphs in a changed label or row).
	changed := true
	for changed {
		changed = false
		for i := 0; i < len(rects); i++ {
			aInf := image.Rect(rects[i].Min.X-diffMergeGapDIP, rects[i].Min.Y-diffMergeGapDIP, rects[i].Max.X+diffMergeGapDIP, rects[i].Max.Y+diffMergeGapDIP)
			for j := i + 1; j < len(rects); j++ {
				if aInf.Overlaps(rects[j]) {
					rects[i] = rects[i].Union(rects[j])
					rects[j] = rects[len(rects)-1]
					rects = rects[:len(rects)-1]
					changed = true
					break
				}
			}
		}
	}

	// Bound total highlight boxes cleanly.
	for len(rects) > maxDiffBoxes {
		bestI, bestJ := 0, 1
		bestWaste := math.MaxInt
		for i := 0; i < len(rects); i++ {
			aArea := rects[i].Dx() * rects[i].Dy()
			for j := i + 1; j < len(rects); j++ {
				u := rects[i].Union(rects[j])
				waste := u.Dx()*u.Dy() - aArea - rects[j].Dx()*rects[j].Dy()
				if waste < bestWaste {
					bestWaste = waste
					bestI, bestJ = i, j
				}
			}
		}
		rects[bestI] = rects[bestI].Union(rects[bestJ])
		rects[bestJ] = rects[len(rects)-1]
		rects = rects[:len(rects)-1]
	}
	return rects
}

func worldPrimitiveRect(layer scene.LayerGPU, b [4]float32, vpDIP image.Rectangle) image.Rectangle {
	t := layer.Transform
	x0, y0 := b[0], b[1]
	x1, y1 := x0+b[2], y0+b[3]
	corners := [4][2]float32{{x0, y0}, {x1, y0}, {x0, y1}, {x1, y1}}
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := -float32(math.MaxFloat32), -float32(math.MaxFloat32)
	for _, c := range corners {
		wx := t[0]*c[0] + t[2]*c[1] + t[4]
		wy := t[1]*c[0] + t[3]*c[1] + t[5]
		if wx < minX {
			minX = wx
		}
		if wy < minY {
			minY = wy
		}
		if wx > maxX {
			maxX = wx
		}
		if wy > maxY {
			maxY = wy
		}
	}
	r := image.Rect(
		int(math.Floor(float64(minX))),
		int(math.Floor(float64(minY))),
		int(math.Ceil(float64(maxX))),
		int(math.Ceil(float64(maxY))),
	)
	if layer.ClipTier() != scene.ClipNone && layer.ClipBounds[2] > 0 && layer.ClipBounds[3] > 0 {
		clipR := image.Rect(
			int(math.Floor(float64(layer.ClipBounds[0]))),
			int(math.Floor(float64(layer.ClipBounds[1]))),
			int(math.Ceil(float64(layer.ClipBounds[0]+layer.ClipBounds[2]))),
			int(math.Ceil(float64(layer.ClipBounds[1]+layer.ClipBounds[3]))),
		)
		r = r.Intersect(clipR)
	}
	return r.Intersect(vpDIP)
}

func hashParam(h uint64, pe scene.ParamEntry) uint64 {
	h = fnvF32Slice(h, pe.Color[:])
	return fnvF32Slice(h, pe.Scalars[:])
}

func hashBrush(h uint64, brushID uint16, brushes []scene.BrushGPU, stops []scene.GradientStopGPU) uint64 {
	if brushID == 0 || int(brushID) >= len(brushes) {
		return h
	}
	br := brushes[brushID]
	h = fnvU32(h, uint32(br.Kind))
	h = fnvU32(h, br.Flags&0xFF)
	h = fnvF32Slice(h, br.P0[:])
	h = fnvF32Slice(h, br.P1[:])
	h = fnvF32Slice(h, br.Color0[:])
	h = fnvF32Slice(h, br.Color1[:])
	h = fnvF32Slice(h, br.Stops[:])
	if br.Flags&scene.BrushFlagMultiStop != 0 {
		stopOff := int((br.Flags >> 8) & 0xFFFF)
		stopCnt := int((br.Flags >> 24) & 0xFF)
		if stopOff >= 0 && stopOff+stopCnt <= len(stops) {
			for _, st := range stops[stopOff : stopOff+stopCnt] {
				h = fnvF32(h, st.Offset)
				h = fnvF32Slice(h, st.Color[:])
			}
		}
	}
	return h
}

func hashAtlasPatch(h uint64, pa *atlas.PagedAtlas, pageID atlas.PageID, uv [4]float32) uint64 {
	if pa == nil {
		return h
	}
	p := pa.Page(pageID)
	if p == nil || !p.Active() || p.W <= 0 || p.H <= 0 || p.BPP <= 0 {
		return h
	}
	u0 := max(int(math.Floor(float64(uv[0]))), 0)
	v0 := max(int(math.Floor(float64(uv[1]))), 0)
	u1 := min(int(math.Ceil(float64(uv[0]+uv[2]))), p.W)
	v1 := min(int(math.Ceil(float64(uv[1]+uv[3]))), p.H)
	if u1 <= u0 || v1 <= v0 {
		return h
	}
	pix := p.Pixels()
	stride := p.W * p.BPP
	rowBytes := (u1 - u0) * p.BPP
	for y := v0; y < v1; y++ {
		off := y*stride + u0*p.BPP
		if off+rowBytes > len(pix) {
			break
		}
		h = fnvBytes(h, pix[off:off+rowBytes])
	}
	return h
}

func fnvU32(h uint64, v uint32) uint64 {
	for shift := uint(0); shift < 32; shift += 8 {
		h ^= uint64(byte(v >> shift))
		h *= fnvPrime64
	}
	return h
}

func fnvF32(h uint64, v float32) uint64 {
	if v == 0 {
		v = 0
	}
	return fnvU32(h, math.Float32bits(v))
}

func fnvF32Slice(h uint64, s []float32) uint64 {
	for _, v := range s {
		h = fnvF32(h, v)
	}
	return h
}

func fnvBytes(h uint64, b []byte) uint64 {
	for _, c := range b {
		h ^= uint64(c)
		h *= fnvPrime64
	}
	return h
}
