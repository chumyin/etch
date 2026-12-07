package collection

import (
	"fmt"
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// VirtualListOpts configures a pure headless viewport-recycled vertical list.
// Only slots whose logical row index or Version changes during scrolling rebuild;
// stationary slots and sub-pixel scroll offsets execute with zero Go allocations.
type VirtualListOpts struct {
	Scroll              *ui.ScrollState
	ItemCount           int
	RowHeight           float32
	ViewportHeight      float32
	Overscan            int
	Version             uint64
	Container           func(*ui.Ctx) ui.Handle
	Render              func(c *ui.Ctx, slot *ui.Handle, rowIndex int, topY float32)
	RenderRow           func(c *ui.Ctx, h ui.Handle, rowIndex int)
	RenderDropIndicator func(c *ui.Ctx, h ui.Handle, insertBefore int)
	Selection           *focus.SelectionModel[int]
	OnActivate          func(rowIndex int)
	OnReorder           func(fromIndex, toIndex int)
	RowLabel            func(rowIndex int) string
	Label               string
	Description         string
	TestID              string
	AccessChild         func(index int) input.AccessNode
}

type virtualListPool struct {
	poolSize     int
	count        int
	itemH        float32
	vpH          float32
	vpW          float32
	overscan     int
	ver          uint64
	scroll       *ui.ScrollState
	slots        []*ui.State[struct{}]
	ys           []*ui.State[float32]
	curIdx       []int
	curY         []float32
	curVer       []uint64
	buildDirty   []bool
	vpRev        *ui.State[int]
	activeIdx    int
	anchorIdx    int
	hasAnchor    bool
	axProvider   *virtualListAccessProvider
	selection    *focus.SelectionModel[int]
	onActivate   func(int)
	containerRef *ui.Ref
	dragPressed  bool
	dragActive    bool
	dragFrom      int
	dragStartWY   float32
	dragDropIdx   *ui.State[int]
	suppressClick bool
	vpOriginY     float32
}

func newVirtualListPool(poolSize int, scroll *ui.ScrollState) *virtualListPool {
	p := &virtualListPool{
		scroll:       scroll,
		vpRev:        ui.NewState(0),
		activeIdx:    -1,
		anchorIdx:    -1,
		containerRef: ui.NewRef(),
		dragFrom:     -1,
		dragDropIdx:  ui.NewState(-1),
	}
	p.axProvider = &virtualListAccessProvider{pool: p}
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

func (p *virtualListPool) scrollRowIntoView(idx int) {
	if p.scroll == nil || p.itemH <= 0 || idx < 0 || idx >= p.count {
		return
	}
	sx, sy := p.scroll.Offset()
	vpH := p.vpH
	if vpH <= 0 {
		_, svh := p.scroll.ViewportSize()
		vpH = svh
	}
	if vpH <= 0 {
		vpH = 600
	}
	rowTop := float32(idx) * p.itemH
	rowBot := rowTop + p.itemH
	nextY := sy
	if rowTop < sy {
		nextY = rowTop
	} else if rowBot > sy+vpH {
		nextY = rowBot - vpH
	}
	if nextY != sy {
		p.scroll.ScrollTo(sx, nextY)
		p.sync(nextY, false)
	}
}

func (p *virtualListPool) selectRangeIndices(from, to int) {
	if p.selection == nil || p.count <= 0 {
		return
	}
	if from > to {
		from, to = to, from
	}
	from = max(0, from)
	to = min(p.count-1, to)
	span := to - from + 1
	if span <= 0 {
		return
	}
	if p.selection.Mode() != focus.SelectionMultiple || span > 10000 {
		p.selection.Select(to)
		return
	}
	batch := make([]int, span)
	for i := range span {
		batch[i] = from + i
	}
	p.selection.SetSelected(batch...)
}

type virtualListAccessProvider struct {
	pool *virtualListPool
	fn   func(index int) input.AccessNode
}

func (a *virtualListAccessProvider) AccessChildCount() int {
	if a == nil || a.pool == nil || a.fn == nil {
		return 0
	}
	return a.pool.count
}

func (a *virtualListAccessProvider) AccessChild(index int) input.AccessNode {
	if a == nil || a.pool == nil || a.fn == nil || index < 0 || index >= a.pool.count {
		return input.AccessNode{}
	}
	an := a.fn(index)
	if an.Bounds == (geom.RectF{}) {
		w := a.pool.vpW
		if w <= 0 && a.pool.scroll != nil {
			w, _ = a.pool.scroll.ViewportSize()
		}
		if w <= 0 {
			w = 300
		}
		an.Bounds = geom.RectF{
			X: 0,
			Y: float64(float32(index) * a.pool.itemH),
			W: float64(w),
			H: float64(a.pool.itemH),
		}
	}
	if an.PosInSet == 0 {
		an.PosInSet = index + 1
	}
	if an.SetSize == 0 {
		an.SetSize = a.pool.count
	}
	if sel := a.pool.selection; sel != nil {
		an.States |= input.AccessSelectable
		if sel.IsSelected(index) {
			an.States |= input.AccessSelected | input.AccessChecked
		}
	}
	if a.pool.scroll != nil && a.pool.itemH > 0 {
		_, sy := a.pool.scroll.Offset()
		vpH := a.pool.vpH
		if vpH <= 0 {
			_, vpH = a.pool.scroll.ViewportSize()
		}
		if vpH > 0 {
			rowTop := an.Bounds.Y
			rowBot := rowTop + an.Bounds.H
			if rowBot <= float64(sy) || rowTop >= float64(sy+vpH) {
				an.States |= input.AccessOffscreen
			}
		}
	}
	return an
}

func (a *virtualListAccessProvider) AccessAction(index int, action input.AccessActionKind, _ input.SurfaceEvent) bool {
	if a == nil || a.pool == nil || index < 0 || index >= a.pool.count {
		return false
	}
	p := a.pool
	switch action {
	case input.AccessFocus:
		p.activeIdx = index
		p.scrollRowIntoView(index)
		return true
	case input.AccessScrollIntoView:
		p.scrollRowIntoView(index)
		return true
	case input.AccessPress:
		p.activeIdx = index
		p.anchorIdx = index
		p.hasAnchor = true
		if p.selection != nil {
			p.selection.Select(index)
		}
		if p.onActivate != nil {
			p.onActivate(index)
		}
		return true
	}
	return false
}

func (a *virtualListAccessProvider) AccessFocusedChild() (int, bool) {
	if a == nil || a.pool == nil {
		return 0, false
	}
	p := a.pool
	if p.activeIdx >= 0 && p.activeIdx < p.count {
		return p.activeIdx, true
	}
	if p.selection != nil {
		if first, ok := p.selection.First(); ok && first >= 0 && first < p.count {
			return first, true
		}
	}
	return 0, false
}

// VirtualList builds a headless, viewport-recycled vertical list backed by a
// fixed-size slot pool in ui and GPU-bound ScrollState scrolling.
func VirtualList(c *ui.Ctx, opts VirtualListOpts) ui.Handle {
	if c == nil || opts.RowHeight <= 0 || (opts.Render == nil && opts.RenderRow == nil) {
		return ui.Handle{}
	}

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		overscan := opts.Overscan
		if overscan == 0 {
			overscan = 2
		} else if overscan < 0 {
			overscan = 0
		}

		initVPH := opts.ViewportHeight
		if initVPH <= 0 {
			initVPH = 600
		}
		initPoolSize := max(int(math.Ceil(float64(initVPH/opts.RowHeight)))+2*overscan+2, 4)

		pool := ui.Use(c, func() *virtualListPool {
			s := opts.Scroll
			if s == nil {
				s = ui.NewScrollState()
			}
			return newVirtualListPool(initPoolSize, s)
		})

		_ = pool.vpRev.Get(c)
		vpH := opts.ViewportHeight
		if vpH <= 0 {
			vpH = max(pool.vpH, 600)
		}
		poolSize := max(int(math.Ceil(float64(vpH/opts.RowHeight)))+2*overscan+2, 4)
		pool.ensureSize(poolSize)

		scroll := opts.Scroll
		if scroll == nil {
			scroll = pool.scroll
		} else {
			pool.scroll = scroll
		}
		pool.count = max(opts.ItemCount, 0)
		pool.itemH = opts.RowHeight
		pool.vpH = vpH
		pool.overscan = overscan
		pool.selection = opts.Selection
		pool.onActivate = opts.OnActivate

		effectiveVer := opts.Version
		if opts.Selection != nil {
			effectiveVer ^= opts.Selection.Version(c) * 0x9e3779b97f4a7c15
		}
		pool.ver = effectiveVer

		_, curSY := scroll.Offset()
		pool.sync(curSY, true)

		totalH := float32(pool.count) * opts.RowHeight

		if opts.Container != nil {
			root = opts.Container(c)
		} else {
			root = ui.Col(c).Size(ui.Fill, ui.Fill)
		}
		root = root.Ref(pool.containerRef)

		var listStates input.AccessStates = input.AccessVertical
		if opts.Selection != nil {
			listStates |= input.AccessFocusable
			if opts.Selection.Mode() == focus.SelectionMultiple {
				listStates |= input.AccessMultiselectable
			}
		}

		root = root.
			Clip(ui.ClipRect).
			OnLayout(func(bounds, _ geom.RectF) {
				pool.vpOriginY = float32(bounds.Y)
			}).
			ScrollState(scroll, ui.ScrollOpts{
				Axes: ui.ScrollVertical,
				OnOffset: func(_, sy float32) {
					pool.sync(sy, false)
				},
			}).
			Access(ui.Access{
				Role:        input.RoleList,
				Label:       opts.Label,
				Description: opts.Description,
				TestID:      opts.TestID,
				States:      listStates,
			})

		if opts.AccessChild != nil {
			pool.axProvider.fn = opts.AccessChild
			root = root.AccessVirtual(pool.axProvider)
		}

		if opts.Selection != nil || opts.OnReorder != nil {
			root = root.
				Focusable().
				OnKeyDown(func(ev *ui.InputEvent) {
					if pool.count <= 0 {
						return
					}
					cur := pool.activeIdx
					if cur < 0 || cur >= pool.count {
						if opts.Selection != nil {
							if first, ok := opts.Selection.First(); ok && first >= 0 && first < pool.count {
								cur = first
							} else {
								cur = 0
							}
						} else {
							cur = 0
						}
					}
					pageStep := max(int(pool.vpH/pool.itemH), 1)
					shift := ev.Mods&input.ModShift != 0
					alt := ev.Mods&input.ModAlt != 0
					cmd := ev.Mods&(input.ModCtrl|input.ModSuper) != 0

					if alt && opts.OnReorder != nil && (ev.Key == input.KeyUp || ev.Key == input.KeyDown) {
						target := cur - 1
						if ev.Key == input.KeyDown {
							target = cur + 1
						}
						if target >= 0 && target < pool.count {
							opts.OnReorder(cur, target)
							pool.activeIdx = target
							if opts.Selection != nil {
								opts.Selection.Select(target)
							}
							pool.scrollRowIntoView(target)
							lbl := fmt.Sprintf("Item %d", cur+1)
							if opts.RowLabel != nil {
								if l := opts.RowLabel(target); l != "" {
									lbl = l
								}
							}
							c.Announce(fmt.Sprintf("Moved %s to position %d of %d", lbl, target+1, pool.count))
						}
						ev.StopPropagation()
						return
					}

					if opts.Selection == nil {
						return
					}

					moveTo := func(nxt int) {
						nxt = max(0, min(nxt, pool.count-1))
						pool.activeIdx = nxt
						if shift && opts.Selection.Mode() == focus.SelectionMultiple {
							anc := cur
							if pool.hasAnchor {
								anc = pool.anchorIdx
							} else {
								pool.anchorIdx = cur
								pool.hasAnchor = true
							}
							pool.selectRangeIndices(anc, nxt)
						} else {
							pool.anchorIdx = nxt
							pool.hasAnchor = true
							opts.Selection.Select(nxt)
						}
						pool.scrollRowIntoView(nxt)
						ev.StopPropagation()
					}

					switch ev.Key {
					case input.KeyUp:
						if pool.activeIdx < 0 {
							moveTo(0)
						} else {
							moveTo(cur - 1)
						}
					case input.KeyDown:
						if pool.activeIdx < 0 {
							moveTo(0)
						} else {
							moveTo(cur + 1)
						}
					case input.KeyHome:
						moveTo(0)
					case input.KeyEnd:
						moveTo(pool.count - 1)
					case input.KeyPageUp:
						moveTo(cur - pageStep)
					case input.KeyPageDown:
						moveTo(cur + pageStep)
					case input.KeyA:
						if cmd && opts.Selection.Mode() == focus.SelectionMultiple && pool.count <= 100000 {
							batch := make([]int, pool.count)
							for i := range pool.count {
								batch[i] = i
							}
							opts.Selection.SetSelected(batch...)
							ev.StopPropagation()
						}
					case input.KeyEnter:
						if opts.OnActivate != nil && cur >= 0 && cur < pool.count {
							opts.OnActivate(cur)
							ev.StopPropagation()
						}
					case input.KeySpace:
						if cur >= 0 && cur < pool.count {
							if opts.Selection.Mode() == focus.SelectionMultiple {
								opts.Selection.Toggle(cur)
							} else {
								opts.Selection.Select(cur)
							}
							if opts.OnActivate != nil {
								opts.OnActivate(cur)
							}
							ev.StopPropagation()
						}
					}
				})
		}

		root.Body(func() {
			content := ui.Box(c).Size(ui.Fill, ui.Px(totalH))
			if opts.ViewportHeight <= 0 {
				content = content.OnLayout(func(bounds, visible geom.RectF) {
					vw := float32(visible.W)
					if vw <= 0 {
						vw = float32(bounds.W)
					}
					if vw > 0 {
						pool.vpW = vw
					}
					vh := float32(visible.H)
					if vh > pool.vpH {
						needed := max(int(math.Ceil(float64(vh/opts.RowHeight)))+2*overscan+2, 4)
						pool.vpH = vh
						if needed > pool.poolSize {
							pool.vpRev.Set(pool.vpRev.Peek() + 1)
						}
					}
				})
			}

			content.Body(func() {
				for s := range pool.poolSize {
					slot := s
					ui.Key(c, slot, func() {
						slotOuter := ui.Box(c).
							Float().
							Pos(0, 0).
							Size(ui.Fill, ui.Px(opts.RowHeight)).
							BindTranslateY(ui.StateFloat(c, pool.ys[slot])).
							RelayoutBoundary()

						slotOuter.Body(func() {
							dirty := pool.buildDirty[slot]
							pool.buildDirty[slot] = false
							ui.ScopeWhen(c, dirty, func(c *ui.Ctx) {
								_ = pool.slots[slot].Get(c)
								idx := pool.curIdx[slot]
								if idx < 0 || idx >= pool.count {
									return
								}
								topY := float32(idx) * opts.RowHeight
								if opts.Render != nil {
									rowH := ui.Box(c).Size(ui.Fill, ui.Fill)
									if opts.Selection != nil || opts.OnActivate != nil || opts.OnReorder != nil {
										rowH = wireVirtualListRowInteraction(c, rowH, idx, pool, opts)
									}
									opts.Render(c, &rowH, idx, topY)
									return
								}
								if opts.RenderRow != nil {
									rowH := ui.Row(c).Size(ui.Fill, ui.Fill)
									if opts.Selection != nil || opts.OnActivate != nil || opts.OnReorder != nil {
										rowH = wireVirtualListRowInteraction(c, rowH, idx, pool, opts)
									}
									opts.RenderRow(c, rowH, idx)
								}
							})
						})
					})
				}
				if dropIdx := pool.dragDropIdx.Get(c); opts.OnReorder != nil && dropIdx >= 0 && dropIdx < pool.count {
					ind := ui.Box(c).
						Float().
						Pos(0, float32(dropIdx)*opts.RowHeight).
						Size(ui.Fill, ui.Px(2)).
						PassThrough()
					if opts.RenderDropIndicator != nil {
						opts.RenderDropIndicator(c, ind, dropIdx)
					}
				}
			})
		})
	})

	return root
}

func wireVirtualListRowInteraction(
	c *ui.Ctx,
	h ui.Handle,
	idx int,
	pool *virtualListPool,
	opts VirtualListOpts,
) ui.Handle {
	if opts.OnReorder != nil {
		h = h.Input(ui.Input{
			Opaque: true,
			OnPointerDown: func(ev *ui.InputEvent) {
				if ev.Button != 0 {
					return
				}
				pool.dragPressed = true
				pool.dragActive = false
				pool.dragFrom = idx
				pool.dragStartWY = ev.WindowY
				ev.SetCapture()
			},
			OnPointerMove: func(ev *ui.InputEvent) {
				if !pool.dragPressed || pool.dragFrom < 0 {
					return
				}
				if !pool.dragActive {
					dy := ev.WindowY - pool.dragStartWY
					if dy < 0 {
						dy = -dy
					}
					if dy < 4 {
						return
					}
					pool.dragActive = true
				}
				localY := ev.WindowY - pool.vpOriginY
				if pool.scroll != nil && pool.itemH > 0 {
					sx, sy := pool.scroll.Offset()
					totalH := float32(pool.count) * pool.itemH
					maxSY := max(totalH-pool.vpH, 0)
					if localY < pool.itemH && sy > 0 {
						nextSY := max(sy-pool.itemH*0.5, 0)
						pool.scroll.ScrollTo(sx, nextSY)
						pool.sync(nextSY, false)
					} else if localY > pool.vpH-pool.itemH && sy < maxSY {
						nextSY := min(sy+pool.itemH*0.5, maxSY)
						pool.scroll.ScrollTo(sx, nextSY)
						pool.sync(nextSY, false)
					}
				}
				_, sy := pool.scroll.Offset()
				contentY := localY + sy
				target := int(contentY / pool.itemH)
				if target < 0 {
					target = 0
				} else if target >= pool.count {
					target = pool.count - 1
				}
				if pool.dragDropIdx.Peek() != target {
					pool.dragDropIdx.Set(target)
				}
			},
			OnPointerUp: func(ev *ui.InputEvent) {
				if !pool.dragPressed {
					return
				}
				wasDrag := pool.dragActive
				from := pool.dragFrom
				to := pool.dragDropIdx.Peek()
				pool.dragPressed = false
				pool.dragActive = false
				pool.dragFrom = -1
				pool.dragDropIdx.Set(-1)
				ev.ReleaseCapture()
				if wasDrag {
					pool.suppressClick = true
				}
				if wasDrag && from >= 0 && to >= 0 && from != to && from < pool.count && to < pool.count {
					opts.OnReorder(from, to)
					pool.activeIdx = to
					if opts.Selection != nil {
						opts.Selection.Select(to)
					}
					lbl := fmt.Sprintf("Item %d", from+1)
					if opts.RowLabel != nil {
						if l := opts.RowLabel(to); l != "" {
							lbl = l
						}
					}
					c.Announce(fmt.Sprintf("Moved %s to position %d of %d", lbl, to+1, pool.count))
				}
			},
			OnPointerCancel: func(ev *ui.InputEvent) {
				if pool.dragPressed {
					pool.dragPressed = false
					pool.dragActive = false
					pool.dragFrom = -1
					pool.dragDropIdx.Set(-1)
					if ev != nil {
						ev.ReleaseCapture()
					}
				}
			},
		})
	}
	return h.OnClick(func(ev *ui.InputEvent) {
		if pool.suppressClick {
			pool.suppressClick = false
			return
		}
		pool.activeIdx = idx
		if opts.Selection != nil {
			switch {
			case ev.Mods&input.ModShift != 0 && opts.Selection.Mode() == focus.SelectionMultiple:
				anc := idx
				if pool.hasAnchor {
					anc = pool.anchorIdx
				} else {
					pool.anchorIdx = idx
					pool.hasAnchor = true
				}
				pool.selectRangeIndices(anc, idx)
			case ev.Mods&(input.ModCtrl|input.ModSuper) != 0 && opts.Selection.Mode() == focus.SelectionMultiple:
				opts.Selection.Toggle(idx)
				pool.anchorIdx = idx
				pool.hasAnchor = true
			default:
				opts.Selection.Select(idx)
				pool.anchorIdx = idx
				pool.hasAnchor = true
			}
			if pool.containerRef != nil {
				pool.containerRef.Focus(ui.FocusOpts{Quiet: true, PreventScroll: true})
			}
			if opts.OnActivate != nil && ev.Clicks >= 2 {
				opts.OnActivate(idx)
			}
			return
		}
		if opts.OnActivate != nil {
			opts.OnActivate(idx)
		}
	})
}
