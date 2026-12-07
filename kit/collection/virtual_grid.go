package collection

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// VirtualGridOpts configures a pure headless 2D viewport-recycled virtual grid.
// Only cell slots whose logical (row, col) coordinates or Version change rebuild
// during horizontal/vertical scrolling.
type VirtualGridOpts struct {
	Scroll       *ui.ScrollState
	RowCount     int
	ColCount     int
	RowHeight    float32
	ColWidth     float32
	RowGap       float32
	ColGap       float32
	OverscanRows int
	OverscanCols int
	ViewportW    float32
	ViewportH    float32
	Version      uint64
	Label        string
	Description  string
	TestID       string
	RenderCell   func(c *ui.Ctx, row, col int, bounds geom.RectF)
}

type virtualGridPool struct {
	poolRows   int
	poolCols   int
	rowCount   int
	colCount   int
	rowH       float32
	colW       float32
	rowGap     float32
	colGap     float32
	overscanR  int
	overscanC  int
	vpW        float32
	vpH        float32
	ver        uint64
	scroll     *ui.ScrollState
	slots      []*ui.State[struct{}]
	xs         []*ui.State[float32]
	ys         []*ui.State[float32]
	curRow     []int
	curCol     []int
	curX       []float32
	curY       []float32
	curVer     []uint64
	buildDirty []bool
	vpRev      *ui.State[int]
}

func newVirtualGridPool(poolRows, poolCols int, scroll *ui.ScrollState) *virtualGridPool {
	p := &virtualGridPool{
		scroll: scroll,
		vpRev:  ui.NewState(0),
	}
	p.ensureSize(poolRows, poolCols)
	return p
}

func (p *virtualGridPool) ensureSize(poolRows, poolCols int) {
	if poolRows == p.poolRows && poolCols == p.poolCols {
		return
	}
	if poolRows < p.poolRows {
		poolRows = p.poolRows
	}
	if poolCols < p.poolCols {
		poolCols = p.poolCols
	}
	total := poolRows * poolCols
	oldTotal := p.poolRows * p.poolCols
	if total <= oldTotal && poolRows == p.poolRows && poolCols == p.poolCols {
		return
	}
	p.poolRows = poolRows
	p.poolCols = poolCols

	// Reallocate cleanly when grid slot dimensions grow so modular indexing stays contiguous.
	p.slots = make([]*ui.State[struct{}], total)
	p.xs = make([]*ui.State[float32], total)
	p.ys = make([]*ui.State[float32], total)
	p.curRow = make([]int, total)
	p.curCol = make([]int, total)
	p.curX = make([]float32, total)
	p.curY = make([]float32, total)
	p.curVer = make([]uint64, total)
	p.buildDirty = make([]bool, total)
	for i := range total {
		p.curRow[i] = -1
		p.curCol[i] = -1
		p.slots[i] = ui.NewState(struct{}{})
		p.xs[i] = ui.NewState(float32(0))
		p.ys[i] = ui.NewState(float32(0))
	}
}

func (p *virtualGridPool) sync(sx, sy float32, inBuild bool) {
	if p.poolRows <= 0 || p.poolCols <= 0 || p.rowH <= 0 || p.colW <= 0 {
		return
	}
	rowPitch := p.rowH + max(p.rowGap, 0)
	colPitch := p.colW + max(p.colGap, 0)

	firstR := 0
	if p.rowCount > p.poolRows {
		firstR = max(int(sy/rowPitch)-p.overscanR, 0)
		maxFirstR := p.rowCount - p.poolRows
		if firstR > maxFirstR {
			firstR = maxFirstR
		}
	}
	endR := min(firstR+p.poolRows, p.rowCount)
	visRows := endR - firstR

	firstC := 0
	if p.colCount > p.poolCols {
		firstC = max(int(sx/colPitch)-p.overscanC, 0)
		maxFirstC := p.colCount - p.poolCols
		if firstC > maxFirstC {
			firstC = maxFirstC
		}
	}
	endC := min(firstC+p.poolCols, p.colCount)
	visCols := endC - firstC

	remR := firstR % p.poolRows
	remC := firstC % p.poolCols

	for sr := range p.poolRows {
		rowIdx := -1
		if visRows == p.poolRows {
			off := sr - remR
			if off < 0 {
				off += p.poolRows
			}
			rowIdx = firstR + off
		} else if sr < endR {
			rowIdx = sr
		}

		for sc := range p.poolCols {
			colIdx := -1
			if rowIdx >= 0 {
				if visCols == p.poolCols {
					off := sc - remC
					if off < 0 {
						off += p.poolCols
					}
					colIdx = firstC + off
				} else if sc < endC {
					colIdx = sc
				}
			}

			slot := sr*p.poolCols + sc
			if rowIdx < 0 || colIdx < 0 {
				if p.curRow[slot] != -1 || p.curCol[slot] != -1 {
					p.curRow[slot] = -1
					p.curCol[slot] = -1
					p.curVer[slot] = p.ver
					if inBuild {
						p.buildDirty[slot] = true
					} else {
						p.slots[slot].Touch()
					}
				}
				continue
			}

			x := float32(colIdx) * colPitch
			y := float32(rowIdx) * rowPitch
			if p.curX[slot] != x {
				p.curX[slot] = x
				p.xs[slot].Set(x)
			}
			if p.curY[slot] != y {
				p.curY[slot] = y
				p.ys[slot].Set(y)
			}
			if p.curRow[slot] != rowIdx || p.curCol[slot] != colIdx || p.curVer[slot] != p.ver {
				p.curRow[slot] = rowIdx
				p.curCol[slot] = colIdx
				p.curVer[slot] = p.ver
				if inBuild {
					p.buildDirty[slot] = true
				} else {
					p.slots[slot].Touch()
				}
			}
		}
	}
}

func resolveOverscan(v int) int {
	if v == 0 {
		return 2
	}
	if v < 0 {
		return 0
	}
	return v
}

// VirtualGrid renders a 2D viewport-recycled scrollable grid backed by a
// fixed-size cell slot pool and GPU-bound ScrollBoth scrolling.
func VirtualGrid(c *ui.Ctx, opts VirtualGridOpts) ui.Handle {
	if c == nil || opts.RenderCell == nil || opts.RowHeight <= 0 || opts.ColWidth <= 0 {
		return ui.Handle{}
	}

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		overR := resolveOverscan(opts.OverscanRows)
		overC := resolveOverscan(opts.OverscanCols)
		rowGap := max(opts.RowGap, 0)
		colGap := max(opts.ColGap, 0)
		rowPitch := opts.RowHeight + rowGap
		colPitch := opts.ColWidth + colGap

		initVPW := opts.ViewportW
		if initVPW <= 0 {
			initVPW = 800
		}
		initVPH := opts.ViewportH
		if initVPH <= 0 {
			initVPH = 600
		}
		initCols := max(int(math.Ceil(float64(initVPW/colPitch)))+2*overC+2, 2)
		initRows := max(int(math.Ceil(float64(initVPH/rowPitch)))+2*overR+2, 2)

		pool := ui.Use(c, func() *virtualGridPool {
			s := opts.Scroll
			if s == nil {
				s = ui.NewScrollState()
			}
			return newVirtualGridPool(initRows, initCols, s)
		})

		_ = pool.vpRev.Get(c)
		vpW := opts.ViewportW
		if vpW <= 0 {
			vpW = max(pool.vpW, 800)
		}
		vpH := opts.ViewportH
		if vpH <= 0 {
			vpH = max(pool.vpH, 600)
		}
		poolCols := max(int(math.Ceil(float64(vpW/colPitch)))+2*overC+2, 2)
		poolRows := max(int(math.Ceil(float64(vpH/rowPitch)))+2*overR+2, 2)
		pool.ensureSize(poolRows, poolCols)

		scroll := opts.Scroll
		if scroll == nil {
			scroll = pool.scroll
		} else {
			pool.scroll = scroll
		}
		pool.rowCount = max(opts.RowCount, 0)
		pool.colCount = max(opts.ColCount, 0)
		pool.rowH = opts.RowHeight
		pool.colW = opts.ColWidth
		pool.rowGap = rowGap
		pool.colGap = colGap
		pool.overscanR = overR
		pool.overscanC = overC
		pool.vpW = vpW
		pool.vpH = vpH
		pool.ver = opts.Version

		curSX, curSY := scroll.Offset()
		pool.sync(curSX, curSY, true)

		var totalW, totalH float32
		if pool.colCount > 0 {
			totalW = float32(pool.colCount)*opts.ColWidth + float32(pool.colCount-1)*colGap
		}
		if pool.rowCount > 0 {
			totalH = float32(pool.rowCount)*opts.RowHeight + float32(pool.rowCount-1)*rowGap
		}

		root = ui.Box(c).
			Size(ui.Fill, ui.Fill).
			Clip(ui.ClipRect).
			ScrollState(scroll, ui.ScrollOpts{
				Axes: ui.ScrollBoth,
				OnOffset: func(sx, sy float32) {
					pool.sync(sx, sy, false)
				},
			}).
			Access(ui.Access{
				Role:        input.RoleGrid,
				Label:       opts.Label,
				Description: opts.Description,
				TestID:      opts.TestID,
				RowCount:    pool.rowCount,
				ColCount:    pool.colCount,
			})

		root.Body(func() {
			content := ui.Box(c).Size(ui.Px(totalW), ui.Px(totalH))
			if opts.ViewportW <= 0 || opts.ViewportH <= 0 {
				content = content.OnLayout(func(_, visible geom.RectF) {
					vw := float32(visible.W)
					vh := float32(visible.H)
					grow := false
					if opts.ViewportW <= 0 && vw > pool.vpW {
						needC := max(int(math.Ceil(float64(vw/colPitch)))+2*overC+2, 2)
						pool.vpW = vw
						if needC > pool.poolCols {
							grow = true
						}
					}
					if opts.ViewportH <= 0 && vh > pool.vpH {
						needR := max(int(math.Ceil(float64(vh/rowPitch)))+2*overR+2, 2)
						pool.vpH = vh
						if needR > pool.poolRows {
							grow = true
						}
					}
					if grow {
						pool.vpRev.Set(pool.vpRev.Peek() + 1)
					}
				})
			}

			content.Body(func() {
				totalSlots := pool.poolRows * pool.poolCols
				for s := range totalSlots {
					slot := s
					ui.Key(c, slot, func() {
						slotOuter := ui.Box(c).
							Float().
							Pos(0, 0).
							Size(ui.Px(opts.ColWidth), ui.Px(opts.RowHeight)).
							BindTranslate(ui.StateFloat(c, pool.xs[slot]), ui.StateFloat(c, pool.ys[slot])).
							RelayoutBoundary()

						slotOuter.Body(func() {
							dirty := pool.buildDirty[slot]
							pool.buildDirty[slot] = false
							ui.ScopeWhen(c, dirty, func(c *ui.Ctx) {
								_ = pool.slots[slot].Get(c)
								r := pool.curRow[slot]
								col := pool.curCol[slot]
								if r < 0 || r >= pool.rowCount || col < 0 || col >= pool.colCount {
									return
								}
								bounds := geom.RectF{
									X: float64(float32(col) * colPitch),
									Y: float64(float32(r) * rowPitch),
									W: float64(opts.ColWidth),
									H: float64(opts.RowHeight),
								}
								opts.RenderCell(c, r, col, bounds)
							})
						})
					})
				}
			})
		})
	})

	return root
}
