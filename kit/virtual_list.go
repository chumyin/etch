package kit

import (
	"math"

	"github.com/ekesti/etch/ui"
)

// VirtualListOpts configures a viewport-recycled vertical list backed by a
// fixed-size slot pool in ui. Only slots whose logical row index changes during
// scrolling rebuild; all stationary slots remain untouched with zero allocations.
type VirtualListOpts struct {
	// Count is the total number of logical rows in the list.
	Count int
	// ItemHeight is the fixed height of each row in DIPs.
	ItemHeight float32
	// ViewportHeight hints the visible viewport height in DIPs used to size the
	// recycled slot pool (defaults to 600 DIPs if <= 0).
	ViewportHeight float32
	// Overscan sets the extra row buffer rendered around the viewport.
	// Zero defaults to 2; negative disables overscan.
	Overscan int
	// Version increments when backing data or sort order changes so active
	// slots refresh cleanly in place without tearing down the slot pool.
	Version uint64
	// Scroll binds an external ScrollState so callers can inspect or drive scroll
	// position. If nil, VirtualList owns an internal ScrollState via ui.Use.
	Scroll *ui.ScrollState
	// Render builds one row at logical index inside the recycled slot container.
	Render func(c *ui.Ctx, index int)
}

type virtualListPool struct {
	poolSize   int
	count      int
	itemH      float32
	vpH        float32
	overscan   int
	ver        uint64
	scroll     *ui.ScrollState
	slots      []*ui.State[struct{}]
	ys         []*ui.State[float32]
	curIdx     []int
	curY       []float32
	curVer     []uint64
	buildDirty []bool
}

func newVirtualListPool(poolSize int, scroll *ui.ScrollState) *virtualListPool {
	p := &virtualListPool{scroll: scroll}
	p.ensureSize(poolSize)
	return p
}

func (p *virtualListPool) ensureSize(poolSize int) {
	if poolSize <= p.poolSize {
		return
	}
	old := p.poolSize
	p.poolSize = poolSize
	for i := old; i < poolSize; i++ {
		p.curIdx = append(p.curIdx, -1)
		p.curY = append(p.curY, 0)
		p.curVer = append(p.curVer, 0)
		p.buildDirty = append(p.buildDirty, false)
		p.slots = append(p.slots, ui.NewState(struct{}{}))
		p.ys = append(p.ys, ui.NewState(float32(0)))
	}
}

func (p *virtualListPool) sync(sy float32, inBuild bool) {
	if p.poolSize <= 0 || p.itemH <= 0 {
		return
	}
	first := 0
	if p.count > p.poolSize {
		first = max(int(sy/p.itemH)-p.overscan, 0)
		maxFirst := p.count - p.poolSize
		if first > maxFirst {
			first = maxFirst
		}
	}
	end := min(first+p.poolSize, p.count)
	for i := range p.poolSize {
		if first+i < end {
			rowIdx := first + i
			slot := rowIdx % p.poolSize
			y := float32(rowIdx) * p.itemH
			if p.curY[slot] != y {
				p.curY[slot] = y
				p.ys[slot].Set(y)
			}
			if p.curIdx[slot] != rowIdx || p.curVer[slot] != p.ver {
				p.curIdx[slot] = rowIdx
				p.curVer[slot] = p.ver
				if inBuild {
					p.buildDirty[slot] = true
				} else {
					p.slots[slot].Touch()
				}
			}
			continue
		}
		// Trailing empty slot when count < poolSize (where first == 0).
		slot := i
		if p.curIdx[slot] != -1 {
			p.curIdx[slot] = -1
			p.curVer[slot] = p.ver
			if inBuild {
				p.buildDirty[slot] = true
			} else {
				p.slots[slot].Touch()
			}
		}
	}
}

// VirtualList renders a scrollable container backed by a fixed pool of recycled
// row scopes sized from ViewportHeight, ItemHeight, and Overscan.
func VirtualList(c *ui.Ctx, opts VirtualListOpts) {
	if c == nil || opts.Render == nil || opts.ItemHeight <= 0 {
		return
	}
	vpH := opts.ViewportHeight
	if vpH <= 0 {
		vpH = 600
	}
	overscan := opts.Overscan
	if overscan == 0 {
		overscan = 2
	} else if overscan < 0 {
		overscan = 0
	}
	poolSize := max(int(math.Ceil(float64(vpH/opts.ItemHeight)))+2*overscan+2, 4)

	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		pool := ui.Use(c, func() *virtualListPool {
			s := opts.Scroll
			if s == nil {
				s = ui.NewScrollState()
			}
			return newVirtualListPool(poolSize, s)
		})
		pool.ensureSize(poolSize)
		scroll := opts.Scroll
		if scroll == nil {
			scroll = pool.scroll
		} else {
			pool.scroll = scroll
		}
		pool.count = max(opts.Count, 0)
		pool.itemH = opts.ItemHeight
		pool.vpH = vpH
		pool.overscan = overscan
		pool.ver = opts.Version

		_, curSY := scroll.Offset()
		pool.sync(curSY, true)

		totalH := float32(pool.count) * opts.ItemHeight

		ui.Col(c).
			Size(ui.Fill, ui.Fill).
			Clip(ui.ClipRect).
			ScrollState(scroll, ui.ScrollOpts{
				Axes: ui.ScrollVertical,
				OnOffset: func(_, sy float32) {
					pool.sync(sy, false)
				},
			}).
			Body(func() {
				ui.Box(c).Size(ui.Fill, ui.Px(totalH)).Body(func() {
					for s := range pool.poolSize {
						slot := s
						ui.Box(c.KeyInt(slot)).
							Float().
							Pos(0, 0).
							Size(ui.Fill, ui.Px(opts.ItemHeight)).
							TranslateY(ui.StateFloat(c, pool.ys[slot])).
							RelayoutBoundary().
							Body(func() {
								dirty := pool.buildDirty[slot]
								pool.buildDirty[slot] = false
								ui.ScopeWhen(c, dirty, func(c *ui.Ctx) {
									_ = pool.slots[slot].Get(c)
									idx := pool.curIdx[slot]
									if idx < 0 || idx >= pool.count {
										return
									}
									opts.Render(c, idx)
								})
							})
					}
				})
			})
	})
}
