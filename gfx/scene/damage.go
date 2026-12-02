package scene

import (
	"image"
	"math"

	"github.com/ekesti/etch/gfx/geom"
)

const (
	maxDamageRects   = 16
	damageMergeSlop  = 256
	damageHistFrames = 4
)

// BlurRegion describes a screen-space backdrop blur area whose sampling
// neighborhood expands intersecting damage rects.
type BlurRegion struct {
	Bounds image.Rectangle
	Radius float32
}

type damageFrame struct {
	rects [maxDamageRects]image.Rectangle
	count int
	full  bool
}

// DamageTracker tracks dirty pixel rectangles per frame with bounded greedy
// coalescing, backdrop-blur bleed expansion, and a 4-frame swapchain
// BufferAge history ring without steady-state heap allocations.
type DamageTracker struct {
	viewport image.Rectangle

	curBuf     [maxDamageRects]image.Rectangle
	curAreas   [maxDamageRects]int
	curLen     int
	curAreaSum int
	curFull    bool

	hist      [damageHistFrames]damageFrame
	histHead  int
	histCount int

	outBuf   [maxDamageRects]image.Rectangle
	outAreas [maxDamageRects]int
}

// NewDamageTracker returns an initialized DamageTracker.
func NewDamageTracker() *DamageTracker {
	return &DamageTracker{
		histHead: damageHistFrames - 1,
	}
}

// SetViewport updates the device-pixel viewport bounds. Any viewport change
// invalidates prior frame history and marks the current frame as full damage.
func (d *DamageTracker) SetViewport(vp image.Rectangle) {
	if vp.Dx() <= 0 || vp.Dy() <= 0 {
		vp = image.Rectangle{}
	}
	if vp == d.viewport {
		return
	}
	d.viewport = vp
	d.histCount = 0
	d.MarkFull()
}

// AddRect converts a DIP rectangle at the given scale factor into conservative
// device-pixel bounds and records it as damage for the current frame.
func (d *DamageTracker) AddRect(r geom.RectF, scale float32) {
	if d.curFull || !(r.W > 0 && r.H > 0) || math.IsNaN(r.X) || math.IsNaN(r.Y) {
		return
	}
	s := float64(scale)
	if !(s > 0) {
		s = 1
	}
	minX := int(math.Floor(r.X * s))
	minY := int(math.Floor(r.Y * s))
	maxX := int(math.Ceil((r.X + r.W) * s))
	maxY := int(math.Ceil((r.Y + r.H) * s))
	d.AddPixelRect(image.Rectangle{
		Min: image.Point{X: minX, Y: minY},
		Max: image.Point{X: maxX, Y: maxY},
	})
}

// AddPixelRect records a device-pixel damage rectangle for the current frame,
// clipping to the viewport, coalescing into at most maxDamageRects buckets, and
// escalating to full damage when total area reaches 75% of the viewport.
func (d *DamageTracker) AddPixelRect(r image.Rectangle) {
	if d.curFull || r.Empty() {
		return
	}
	if !d.viewport.Empty() {
		r = r.Intersect(d.viewport)
		if r.Empty() {
			return
		}
	}
	addCoalescedRect(&d.curBuf, &d.curAreas, &d.curLen, &d.curAreaSum, r)
	if !d.viewport.Empty() && d.curAreaSum*4 >= rectArea(d.viewport)*3 {
		d.MarkFull()
	}
}

// MarkFull escalates the current frame to full-viewport damage.
func (d *DamageTracker) MarkFull() {
	d.curFull = true
	d.curLen = 0
	d.curAreaSum = 0
}

// ResetHistory invalidates prior committed frames so multi-buffer age queries
// require a fresh full-frame damage pass (e.g. on DPI scale changes).
func (d *DamageTracker) ResetHistory() {
	d.histCount = 0
}

// HasPending reports whether damage has been recorded for the current
// uncommitted frame.
func (d *DamageTracker) HasPending() bool {
	return d.curFull || d.curLen > 0
}

// ExpandForBlur expands any current-frame damage within ceil(3*Radius) of a blur
// region across the affected portion of the blur region, propagating output across
// distinct blur regions without self-feedback or heap allocations.
func (d *DamageTracker) ExpandForBlur(regions []BlurRegion) {
	if d.curFull || d.curLen == 0 || len(regions) == 0 {
		return
	}
	hasVP := !d.viewport.Empty()

	const maxFrontier = 32
	type frontierItem struct {
		rect image.Rectangle
		src  int16
	}
	var curBuf, nextBuf [maxFrontier]frontierItem
	curLen := min(d.curLen, maxFrontier)
	for i := 0; i < curLen; i++ {
		curBuf[i] = frontierItem{rect: d.curBuf[i], src: -1}
	}

	maxRounds := len(regions)
	if maxRounds > 8 {
		maxRounds = 8
	}
	for round := 0; round < maxRounds && curLen > 0 && !d.curFull; round++ {
		nextLen := 0
		for idx, reg := range regions {
			if !(reg.Radius > 0) {
				continue
			}
			regBounds := reg.Bounds
			if hasVP {
				regBounds = regBounds.Intersect(d.viewport)
			}
			if regBounds.Empty() {
				continue
			}
			pad := int(math.Ceil(float64(reg.Radius) * 3))
			if pad <= 0 {
				continue
			}

			for i := 0; i < curLen; i++ {
				item := curBuf[i]
				if int(item.src) == idx {
					continue
				}
				halo := item.rect.Inset(-pad).Intersect(regBounds)
				if halo.Empty() || rectInAny(halo, d.curBuf[:d.curLen]) {
					continue
				}
				d.AddPixelRect(halo)
				if d.curFull {
					return
				}
				if nextLen < maxFrontier {
					nextBuf[nextLen] = frontierItem{rect: halo, src: int16(idx)}
					nextLen++
				}
			}
		}
		if nextLen == 0 {
			return
		}
		copy(curBuf[:nextLen], nextBuf[:nextLen])
		curLen = nextLen
	}
}

func rectInAny(r image.Rectangle, list []image.Rectangle) bool {
	for i := range list {
		if r.In(list[i]) {
			return true
		}
	}
	return false
}

// CommitFrame pushes the current frame's damage into the circular history ring
// and resets the current-frame accumulator for the next frame.
func (d *DamageTracker) CommitFrame() {
	next := (d.histHead + 1) % damageHistFrames
	slot := &d.hist[next]
	slot.full = d.curFull
	slot.count = d.curLen
	if !d.curFull && d.curLen > 0 {
		copy(slot.rects[:d.curLen], d.curBuf[:d.curLen])
	}
	d.histHead = next
	if d.histCount < damageHistFrames {
		d.histCount++
	}
	d.curLen = 0
	d.curAreaSum = 0
	d.curFull = false
}

// DamageForBufferAge returns the coalesced damage rectangles accumulated over
// the last age committed frames (1 = latest frame), or full=true when the age
// exceeds tracked history, a full-damage frame occurred, or total damage
// reaches 75% of the viewport.
//
// The returned slice aliases internal DamageTracker storage until the next
// DamageForBufferAge call.
func (d *DamageTracker) DamageForBufferAge(age int) (rects []image.Rectangle, full bool) {
	if d.histCount == 0 {
		return nil, true
	}
	if d.viewport.Empty() {
		return nil, false
	}
	if age <= 0 || age > d.histCount {
		return nil, true
	}
	if age == 1 {
		slot := &d.hist[d.histHead]
		if slot.full {
			return nil, true
		}
		if slot.count == 0 {
			return nil, false
		}
		copy(d.outBuf[:slot.count], slot.rects[:slot.count])
		return d.outBuf[:slot.count], false
	}

	outLen := 0
	outAreaSum := 0
	vpArea := rectArea(d.viewport)
	for i := 0; i < age; i++ {
		idx := (d.histHead - i + damageHistFrames) % damageHistFrames
		slot := &d.hist[idx]
		if slot.full {
			return nil, true
		}
		for j := 0; j < slot.count; j++ {
			addCoalescedRect(&d.outBuf, &d.outAreas, &outLen, &outAreaSum, slot.rects[j])
		}
	}
	if outLen == 0 {
		return nil, false
	}
	if vpArea > 0 && outAreaSum*4 >= vpArea*3 {
		return nil, true
	}
	return d.outBuf[:outLen], false
}

func addCoalescedRect(buf *[maxDamageRects]image.Rectangle, areas *[maxDamageRects]int, n *int, areaSum *int, r image.Rectangle) {
	rx0, ry0, rx1, ry1 := r.Min.X, r.Min.Y, r.Max.X, r.Max.Y
	ra := (rx1 - rx0) * (ry1 - ry0)
	if ra <= 0 {
		return
	}
	count := *n
	bestIdx := -1
	bestWaste := math.MaxInt
	var bestU image.Rectangle
	var bestUA int
	// Scan backward to hit recently added spatially local buckets first.
	for i := count - 1; i >= 0; i-- {
		bi := buf[i]
		// Fast exit: r is already completely covered by an existing damage bucket.
		if rx0 >= bi.Min.X && ry0 >= bi.Min.Y && rx1 <= bi.Max.X && ry1 <= bi.Max.Y {
			return
		}
		x0 := bi.Min.X
		if rx0 < x0 {
			x0 = rx0
		}
		y0 := bi.Min.Y
		if ry0 < y0 {
			y0 = ry0
		}
		x1 := bi.Max.X
		if rx1 > x1 {
			x1 = rx1
		}
		y1 := bi.Max.Y
		if ry1 > y1 {
			y1 = ry1
		}
		ua := (x1 - x0) * (y1 - y0)
		waste := ua - areas[i] - ra
		if waste < bestWaste {
			bestWaste = waste
			bestIdx = i
			bestU = image.Rectangle{Min: image.Point{X: x0, Y: y0}, Max: image.Point{X: x1, Y: y1}}
			bestUA = ua
			if waste <= 0 {
				break
			}
		}
	}
	if bestIdx >= 0 && bestWaste <= damageMergeSlop {
		*areaSum += bestUA - areas[bestIdx]
		buf[bestIdx] = bestU
		areas[bestIdx] = bestUA
		collapseZeroWaste(buf, areas, n, areaSum, bestIdx)
		return
	}
	if count < maxDamageRects {
		buf[count] = r
		areas[count] = ra
		*n = count + 1
		*areaSum += ra
		return
	}
	pa, pb, pairWaste, pu, pua := bestMergePair(buf[:count], areas[:count], bestWaste)
	if pa >= 0 && pairWaste < bestWaste {
		*areaSum += pua - areas[pa] - areas[pb] + ra
		buf[pa] = pu
		areas[pa] = pua
		buf[pb] = r
		areas[pb] = ra
		collapseZeroWaste(buf, areas, n, areaSum, pa)
	} else {
		*areaSum += bestUA - areas[bestIdx]
		buf[bestIdx] = bestU
		areas[bestIdx] = bestUA
		collapseZeroWaste(buf, areas, n, areaSum, bestIdx)
	}
}

func collapseZeroWaste(buf *[maxDamageRects]image.Rectangle, areas *[maxDamageRects]int, n *int, areaSum *int, idx int) {
	for {
		merged := false
		count := *n
		bi := buf[idx]
		ai := areas[idx]
		for j := 0; j < count; j++ {
			if j == idx {
				continue
			}
			bj := buf[j]
			// Strictly separated rectangles cannot merge with <= 0 waste.
			if bj.Min.X > bi.Max.X || bj.Max.X < bi.Min.X || bj.Min.Y > bi.Max.Y || bj.Max.Y < bi.Min.Y {
				continue
			}
			x0 := bi.Min.X
			if bj.Min.X < x0 {
				x0 = bj.Min.X
			}
			y0 := bi.Min.Y
			if bj.Min.Y < y0 {
				y0 = bj.Min.Y
			}
			x1 := bi.Max.X
			if bj.Max.X > x1 {
				x1 = bj.Max.X
			}
			y1 := bi.Max.Y
			if bj.Max.Y > y1 {
				y1 = bj.Max.Y
			}
			ua := (x1 - x0) * (y1 - y0)
			diff := ua - ai - areas[j]
			if diff <= 0 {
				*areaSum += diff
				buf[idx] = image.Rectangle{Min: image.Point{X: x0, Y: y0}, Max: image.Point{X: x1, Y: y1}}
				areas[idx] = ua
				last := count - 1
				if j != last {
					buf[j] = buf[last]
					areas[j] = areas[last]
					if idx == last {
						idx = j
					}
				}
				*n = last
				merged = true
				break
			}
		}
		if !merged {
			return
		}
	}
}

func bestMergePair(rects []image.Rectangle, areas []int, limit int) (a, b, waste int, bestU image.Rectangle, bestUA int) {
	a, b = -1, -1
	waste = limit
	n := len(rects)
	for i := 0; i < n; i++ {
		ri := rects[i]
		rix0, riy0, rix1, riy1 := ri.Min.X, ri.Min.Y, ri.Max.X, ri.Max.Y
		ai := areas[i]
		for j := i + 1; j < n; j++ {
			rj := rects[j]
			x0 := rix0
			if rj.Min.X < x0 {
				x0 = rj.Min.X
			}
			y0 := riy0
			if rj.Min.Y < y0 {
				y0 = rj.Min.Y
			}
			x1 := rix1
			if rj.Max.X > x1 {
				x1 = rj.Max.X
			}
			y1 := riy1
			if rj.Max.Y > y1 {
				y1 = rj.Max.Y
			}
			ua := (x1 - x0) * (y1 - y0)
			w := ua - ai - areas[j]
			if w < waste {
				waste = w
				a, b = i, j
				bestU = image.Rectangle{Min: image.Point{X: x0, Y: y0}, Max: image.Point{X: x1, Y: y1}}
				bestUA = ua
				if waste <= 0 {
					return a, b, waste, bestU, bestUA
				}
			}
		}
	}
	return a, b, waste, bestU, bestUA
}

func rectArea(r image.Rectangle) int {
	if r.Empty() {
		return 0
	}
	return r.Dx() * r.Dy()
}

// LastCommittedRects appends the most recently recorded hardware damage rectangles
// into dst[:0] without altering DamageTracker history, reporting whether that
// frame was full-surface damage.
func (d *DamageTracker) LastCommittedRects(dst []image.Rectangle) ([]image.Rectangle, bool) {
	out := dst[:0]
	if d == nil || d.histCount == 0 {
		return out, false
	}
	f := &d.hist[d.histHead]
	if f.count > 0 {
		out = append(out, f.rects[:f.count]...)
	}
	return out, f.full
}
