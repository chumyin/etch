package scene

import (
	"image"
	"math"

	"github.com/ekesti/etch/internal/platform"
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

	curBuf   [maxDamageRects]image.Rectangle
	curAreas [maxDamageRects]int
	curLen   int
	curFull  bool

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
func (d *DamageTracker) AddRect(r platform.RectF, scale float32) {
	if d.curFull || !(r.W > 0 && r.H > 0) || math.IsNaN(r.X) || math.IsNaN(r.Y) {
		return
	}
	s := float64(scale)
	if s < 1 || math.IsNaN(s) {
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
	addCoalescedRect(&d.curBuf, &d.curAreas, &d.curLen, r)
	if !d.viewport.Empty() && exceedsFullThreshold(d.curAreas[:d.curLen], rectArea(d.viewport)) {
		d.MarkFull()
	}
}

// MarkFull escalates the current frame to full-viewport damage.
func (d *DamageTracker) MarkFull() {
	d.curFull = true
	d.curLen = 0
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

// ExpandForBlur expands any current-frame damage intersecting a blur region by
// ceil(3*Radius) clamped to the viewport, iterating until multi-region
// propagation converges or the frame escalates to full damage.
func (d *DamageTracker) ExpandForBlur(regions []BlurRegion) {
	if d.curFull || d.curLen == 0 || len(regions) == 0 {
		return
	}
	var fired [32]uint64
	hasVP := !d.viewport.Empty()
	maxIters := len(regions) + 1
	for iter := 0; iter < maxIters && !d.curFull; iter++ {
		changed := false
		for idx, reg := range regions {
			if idx < len(fired)*64 && fired[idx/64]&(uint64(1)<<(idx%64)) != 0 {
				continue
			}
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
			var snap [maxDamageRects]image.Rectangle
			snapLen := d.curLen
			copy(snap[:snapLen], d.curBuf[:snapLen])

			regionHit := false
			for i := 0; i < snapLen; i++ {
				inter := snap[i].Intersect(regBounds)
				if inter.Empty() {
					continue
				}
				regionHit = true
				halo := inter.Inset(-pad)
				if hasVP {
					halo = halo.Intersect(d.viewport)
				}
				if !halo.In(snap[i]) {
					d.AddPixelRect(halo)
					changed = true
				}
				if d.curFull {
					return
				}
			}
			if regionHit && idx < len(fired)*64 {
				fired[idx/64] |= uint64(1) << (idx % 64)
			}
		}
		if !changed {
			return
		}
	}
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
	for i := 0; i < age; i++ {
		idx := (d.histHead - i + damageHistFrames) % damageHistFrames
		slot := &d.hist[idx]
		if slot.full {
			return nil, true
		}
		for j := 0; j < slot.count; j++ {
			addCoalescedRect(&d.outBuf, &d.outAreas, &outLen, slot.rects[j])
		}
	}
	if outLen == 0 {
		return nil, false
	}
	if exceedsFullThreshold(d.outAreas[:outLen], rectArea(d.viewport)) {
		return nil, true
	}
	return d.outBuf[:outLen], false
}

func addCoalescedRect(buf *[maxDamageRects]image.Rectangle, areas *[maxDamageRects]int, n *int, r image.Rectangle) {
	ra := rectArea(r)
	if ra <= 0 {
		return
	}
	count := *n
	bestIdx := -1
	bestWaste := math.MaxInt
	for i := 0; i < count; i++ {
		u := buf[i].Union(r)
		waste := rectArea(u) - areas[i] - ra
		if waste < bestWaste {
			bestWaste = waste
			bestIdx = i
		}
	}
	if bestIdx >= 0 && bestWaste <= damageMergeSlop {
		buf[bestIdx] = buf[bestIdx].Union(r)
		areas[bestIdx] = rectArea(buf[bestIdx])
		collapseZeroWaste(buf, areas, n, bestIdx)
		return
	}
	if count < maxDamageRects {
		buf[count] = r
		areas[count] = ra
		*n = count + 1
		return
	}
	pa, pb, pairWaste := bestMergePair(buf[:count], areas[:count])
	if pa >= 0 && pairWaste < bestWaste {
		buf[pa] = buf[pa].Union(buf[pb])
		areas[pa] = rectArea(buf[pa])
		buf[pb] = r
		areas[pb] = ra
		collapseZeroWaste(buf, areas, n, pa)
	} else {
		buf[bestIdx] = buf[bestIdx].Union(r)
		areas[bestIdx] = rectArea(buf[bestIdx])
		collapseZeroWaste(buf, areas, n, bestIdx)
	}
}

func collapseZeroWaste(buf *[maxDamageRects]image.Rectangle, areas *[maxDamageRects]int, n *int, idx int) {
	for {
		merged := false
		count := *n
		for j := 0; j < count; j++ {
			if j == idx {
				continue
			}
			u := buf[idx].Union(buf[j])
			ua := rectArea(u)
			if ua-areas[idx]-areas[j] <= 0 {
				buf[idx] = u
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

func bestMergePair(rects []image.Rectangle, areas []int) (a, b, waste int) {
	a, b = -1, -1
	waste = math.MaxInt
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

func exceedsFullThreshold(areas []int, vpArea int) bool {
	if vpArea <= 0 {
		return false
	}
	var total int64
	for _, a := range areas {
		total += int64(a)
	}
	return total*4 >= int64(vpArea)*3
}

func rectArea(r image.Rectangle) int {
	if r.Empty() {
		return 0
	}
	return r.Dx() * r.Dy()
}
