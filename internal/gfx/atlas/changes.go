package atlas

import "image"

// maxUploadRects bounds direct uncoalesced dirty rect lists per Changes call.
// maxCoalesceRects caps the greedy pair-merge bucket count for larger bursts.
const (
	maxUploadRects   = 32
	maxCoalesceRects = 16
)

// mergeWasteSlop lets nearby rects (such as consecutive shelf glyphs with a 1px
// padding gap) coalesce when their union adds negligible wasted area.
const mergeWasteSlop = 256

// ChangeScratch holds caller-owned temporary buffers for zero-alloc,
// read-lock-safe Page.AppendChanges calls across concurrent windows/readers.
type ChangeScratch struct {
	areas [maxCoalesceRects]int
}

// AppendChanges appends the dirty rectangles updated since (gen, version) into
// dst without mutating Page state (safe under shared RLock) and returns the
// updated slice, current page generation, current page version, and whether a
// full-page upload is required.
func (p *Page) AppendChanges(dst []image.Rectangle, scratch *ChangeScratch, gen, version uint64) (rects []image.Rectangle, nextGen, nextVersion uint64, full bool) {
	if p == nil || !p.active {
		return dst, 0, 0, true
	}
	if gen != p.gen {
		return dst, p.gen, p.version, true
	}
	if version == p.version {
		return dst, p.gen, p.version, false
	}
	if len(p.log) == 0 || version < p.logMinVer || version > p.version {
		return dst, p.gen, p.version, true
	}
	start := len(p.log)
	for start > 0 && p.log[start-1].version > version {
		start--
	}
	tail := p.log[start:]
	if len(tail) == 0 {
		return dst, p.gen, p.version, false
	}
	if scratch == nil {
		var local ChangeScratch
		return coalesceRects(dst, &local.areas, tail), p.gen, p.version, false
	}
	return coalesceRects(dst, &scratch.areas, tail), p.gen, p.version, false
}

// AppendInitialChanges appends the dirty rectangles written since page creation
// or last reset into dst, avoiding full-page uploads of empty texels when a new
// GPU page is ensured. Returns full=false with empty rects when no writes exist.
func (p *Page) AppendInitialChanges(dst []image.Rectangle, scratch *ChangeScratch) (rects []image.Rectangle, full bool) {
	if p == nil || !p.active {
		return dst, true
	}
	if p.version == p.logMinVer {
		return dst, false
	}
	out, _, _, full := p.AppendChanges(dst, scratch, p.gen, p.logMinVer)
	return out, full
}

// Changes returns the dirty rectangles updated since version on generation gen,
// coalesced into at most maxUploadRects tight rectangles without mutating Page state.
// Prefer AppendChanges with a caller-owned ChangeScratch for zero-alloc hot loops.
func (p *Page) Changes(gen, version uint64) (rects []image.Rectangle, full bool) {
	var scratch ChangeScratch
	buf := make([]image.Rectangle, 0, maxCoalesceRects)
	out, _, _, full := p.AppendChanges(buf, &scratch, gen, version)
	if full || len(out) == 0 {
		return nil, full
	}
	return out, false
}

func unionRectInline(a, b image.Rectangle) (u image.Rectangle, area int) {
	x0 := a.Min.X
	if b.Min.X < x0 {
		x0 = b.Min.X
	}
	y0 := a.Min.Y
	if b.Min.Y < y0 {
		y0 = b.Min.Y
	}
	x1 := a.Max.X
	if b.Max.X > x1 {
		x1 = b.Max.X
	}
	y1 := a.Max.Y
	if b.Max.Y > y1 {
		y1 = b.Max.Y
	}
	return image.Rectangle{Min: image.Point{X: x0, Y: y0}, Max: image.Point{X: x1, Y: y1}}, (x1 - x0) * (y1 - y0)
}

func coalesceRects(dst []image.Rectangle, areas *[maxCoalesceRects]int, log []atlasChange) []image.Rectangle {
	for _, c := range log {
		r := c.r
		ra := (r.Max.X - r.Min.X) * (r.Max.Y - r.Min.Y)
		if ra <= 0 {
			continue
		}
		bestIdx := -1
		bestWaste := int(^uint(0) >> 1)
		var bestU image.Rectangle
		var bestUA int
		for i := len(dst) - 1; i >= 0; i-- {
			u, ua := unionRectInline(dst[i], r)
			waste := ua - areas[i] - ra
			if waste < bestWaste {
				bestWaste = waste
				bestIdx = i
				bestU = u
				bestUA = ua
				if waste <= 0 {
					break
				}
			}
		}
		if bestIdx >= 0 && bestWaste <= mergeWasteSlop {
			dst[bestIdx] = bestU
			areas[bestIdx] = bestUA
			continue
		}
		if len(dst) < maxCoalesceRects {
			i := len(dst)
			dst = append(dst, r)
			areas[i] = ra
			continue
		}
		// Full bucket array: compare adding r into bestIdx vs merging the
		// tightest existing pair (pa, pb) to free a bucket for r.
		pa, pb, pairWaste, pu, pua := bestMergePair(dst, areas)
		if pa >= 0 && pairWaste < bestWaste {
			dst[pa] = pu
			areas[pa] = pua
			dst[pb] = r
			areas[pb] = ra
		} else {
			dst[bestIdx] = bestU
			areas[bestIdx] = bestUA
		}
	}
	return dst
}

func bestMergePair(rects []image.Rectangle, areas *[maxCoalesceRects]int) (a, b, waste int, bestU image.Rectangle, bestUA int) {
	a, b = -1, -1
	waste = int(^uint(0) >> 1)
	for i := range rects {
		ri := rects[i]
		ai := areas[i]
		for j := i + 1; j < len(rects); j++ {
			u, ua := unionRectInline(ri, rects[j])
			w := ua - ai - areas[j]
			if w < waste {
				waste = w
				a, b = i, j
				bestU = u
				bestUA = ua
				if waste <= 0 {
					return a, b, waste, bestU, bestUA
				}
			}
		}
	}
	return a, b, waste, bestU, bestUA
}
