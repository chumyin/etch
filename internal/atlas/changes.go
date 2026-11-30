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

// Changes returns the dirty rectangles updated since version on generation gen,
// coalesced into at most maxUploadRects tight rectangles without heap allocations.
// It reports full=true when generation changed or history wrapped.
//
// The returned slice aliases internal Page storage until the next Changes call.
func (p *Page) Changes(gen, version uint64) (rects []image.Rectangle, full bool) {
	if p == nil || !p.active || gen != p.gen {
		return nil, true
	}
	if version == p.version {
		return nil, false
	}
	if len(p.log) == 0 || p.log[0].version > version+1 {
		return nil, true
	}
	start := len(p.log)
	for start > 0 && p.log[start-1].version > version {
		start--
	}
	tail := p.log[start:]
	if len(tail) == 0 {
		return nil, false
	}
	if len(tail) <= maxUploadRects {
		dst := p.changeBuf[:0]
		for _, c := range tail {
			dst = append(dst, c.r)
		}
		return dst, false
	}
	return coalesceRects(p.changeBuf[:0], &p.changeAreas, tail), false
}

func coalesceRects(dst []image.Rectangle, areas *[maxCoalesceRects]int, log []atlasChange) []image.Rectangle {
	for _, c := range log {
		r := c.r
		ra := rectArea(r)
		if ra <= 0 {
			continue
		}
		bestIdx := -1
		bestWaste := int(^uint(0) >> 1)
		for i := range dst {
			u := dst[i].Union(r)
			waste := rectArea(u) - areas[i] - ra
			if waste < bestWaste {
				bestWaste = waste
				bestIdx = i
			}
		}
		if bestIdx >= 0 && bestWaste <= mergeWasteSlop {
			dst[bestIdx] = dst[bestIdx].Union(r)
			areas[bestIdx] = rectArea(dst[bestIdx])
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
		pa, pb, pairWaste := bestMergePair(dst, areas)
		if pa >= 0 && pairWaste < bestWaste {
			dst[pa] = dst[pa].Union(dst[pb])
			areas[pa] = rectArea(dst[pa])
			dst[pb] = r
			areas[pb] = ra
		} else {
			dst[bestIdx] = dst[bestIdx].Union(r)
			areas[bestIdx] = rectArea(dst[bestIdx])
		}
	}
	return dst
}

func bestMergePair(rects []image.Rectangle, areas *[maxCoalesceRects]int) (a, b, waste int) {
	a, b = -1, -1
	waste = int(^uint(0) >> 1)
	for i := range rects {
		ri := rects[i]
		ai := areas[i]
		for j := i + 1; j < len(rects); j++ {
			w := rectArea(ri.Union(rects[j])) - ai - areas[j]
			if w < waste {
				waste = w
				a, b = i, j
				if waste <= 0 {
					return a, b, waste
				}
			}
		}
	}
	return a, b, waste
}

func rectArea(r image.Rectangle) int {
	if r.Empty() {
		return 0
	}
	return r.Dx() * r.Dy()
}
