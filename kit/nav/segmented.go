package nav

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// SegmentedOpts configures a headless WAI-ARIA Segmented control with a
// spring-animated selection indicator.
type SegmentedOpts[T any] struct {
	Orientation  focus.Orientation
	NoLoop       bool
	RTL          bool
	Disabled     bool
	ItemDisabled func(T) bool
	ItemLabel    func(T) string
	ItemTestID   func(T) string
	Label        string
	Description  string
	TestID       string
	DescribedBy  []*ui.Ref
	Spring       ui.SpringSpec
	OnChange     func(T)
}

// SegmentedItemState describes the live per-item state passed to the item
// render callback inside SegmentedParts[T].RenderItems.
type SegmentedItemState struct {
	Selected bool
	Focused  bool
	Disabled bool
	Index    int
	Count    int
}

// SegmentedParts exposes the pre-wired Root, floating spring-animated
// Indicator handle and coordinates, active value, and RenderItems builder.
type SegmentedParts[T any] struct {
	Root         ui.Handle
	Indicator    ui.Handle
	IndicatorX   float32
	IndicatorY   float32
	IndicatorW   float32
	IndicatorH   float32
	HasIndicator bool
	Active       T
	RenderItems  func(func(c *ui.Ctx, h ui.Handle, item T, st SegmentedItemState))
}

type segmentedRect struct {
	x, y, w, h float32
}

type segmentedCtrl[T comparable] struct {
	roving        *focus.RovingController
	focusedIdx    *ui.State[int]
	fallbackState *ui.State[T]
	layoutGen     *ui.State[uint64]
	rootBounds    geom.RectF
	hasRootBounds bool
	itemBounds    []geom.RectF
	hasItemBounds []bool
	curActiveIdx  int
	measured      segmentedRect
	hasMeasured   bool
	indInit       bool
	prevActive    T
	hasPrevActive bool
}

func (c *segmentedCtrl[T]) ensureItemCap(n int) {
	if cap(c.itemBounds) < n {
		nb := make([]geom.RectF, n)
		nh := make([]bool, n)
		copy(nb, c.itemBounds)
		copy(nh, c.hasItemBounds)
		c.itemBounds = nb
		c.hasItemBounds = nh
		return
	}
	prev := len(c.itemBounds)
	c.itemBounds = c.itemBounds[:n]
	c.hasItemBounds = c.hasItemBounds[:n]
	for i := prev; i < n; i++ {
		c.itemBounds[i] = geom.RectF{}
		c.hasItemBounds[i] = false
	}
}

func (c *segmentedCtrl[T]) activeIndicatorRect(idx int) (segmentedRect, bool) {
	if !c.hasRootBounds || idx < 0 || idx >= len(c.itemBounds) || !c.hasItemBounds[idx] {
		return segmentedRect{}, false
	}
	ib := c.itemBounds[idx]
	rb := c.rootBounds
	return segmentedRect{
		x: float32(ib.X - rb.X),
		y: float32(ib.Y - rb.Y),
		w: float32(ib.W),
		h: float32(ib.H),
	}, true
}

func (c *segmentedCtrl[T]) syncTarget() {
	rect, ok := c.activeIndicatorRect(c.curActiveIdx)
	if !ok {
		return
	}
	if !c.hasMeasured || c.measured != rect {
		c.measured = rect
		c.hasMeasured = true
		c.layoutGen.Set(c.layoutGen.Peek() + 1)
	}
}

// Segmented builds a headless WAI-ARIA segmented control (RoleRadioGroup root,
// RoleRadio item handles with AccessChecked and AccessSegment, roving keyboard
// navigation, and a spring-animated floating Indicator handle) inside an
// isolated ui.Scope.
func Segmented[T comparable](
	c *ui.Ctx,
	active *ui.State[T],
	items []T,
	render func(c *ui.Ctx, parts SegmentedParts[T]),
	opts ...SegmentedOpts[T],
) ui.Handle {
	var o SegmentedOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}

	dipSpring := o.Spring.ForDIP()
	loop := !o.NoLoop
	rovingOpts := focus.RovingOpts{
		Orientation: o.Orientation,
		Loop:        loop,
		RTL:         o.RTL,
	}

	var root ui.Handle
	ui.Boundary(c, func(c *ui.Ctx) {
		ctrl := ui.Use(c, func() *segmentedCtrl[T] {
			var initVal T
			if len(items) > 0 {
				initVal = items[0]
			}
			initIdx := 0
			if active != nil {
				if idx := indexOfTab(items, active.Peek()); idx >= 0 {
					initIdx = idx
				}
			}
			return &segmentedCtrl[T]{
				roving:        focus.NewRovingController(rovingOpts, initIdx),
				focusedIdx:    ui.NewState(-1),
				fallbackState: ui.NewState(initVal),
				layoutGen:     ui.NewState[uint64](0),
				curActiveIdx:  -1,
			}
		})
		ctrl.roving.SetOpts(rovingOpts)
		ctrl.ensureItemCap(len(items))

		activeState := active
		if activeState == nil {
			activeState = ctrl.fallbackState
		}
		activeVal := activeState.Get(c)
		_ = ctrl.layoutGen.Get(c)
		focusedIdx := ctrl.focusedIdx.Get(c)

		activeIdx := indexOfTab(items, activeVal)
		ctrl.curActiveIdx = activeIdx

		count := len(items)
		isItemDisabled := func(i int) bool {
			if i < 0 || i >= count {
				return true
			}
			return o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(items[i]))
		}

		if !ctrl.hasPrevActive || ctrl.prevActive != activeVal {
			ctrl.prevActive = activeVal
			ctrl.hasPrevActive = true
			if activeIdx >= 0 && !isItemDisabled(activeIdx) {
				ctrl.roving.SetActive(activeIdx)
			}
		}

		var targetRect segmentedRect
		hasTarget := false
		if activeIdx >= 0 {
			if r, ok := ctrl.activeIndicatorRect(activeIdx); ok {
				targetRect = r
				hasTarget = true
			} else if ctrl.hasMeasured {
				targetRect = ctrl.measured
				hasTarget = true
			}
		}

		var targetX, targetY, targetW, targetH float32
		snap := true
		if hasTarget {
			targetX, targetY, targetW, targetH = targetRect.x, targetRect.y, targetRect.w, targetRect.h
			snap = !ctrl.indInit
			ctrl.measured = targetRect
			ctrl.hasMeasured = true
			ctrl.indInit = true
		} else {
			ctrl.indInit = false
			ctrl.hasMeasured = false
		}

		sp := dipSpring
		if snap {
			sp.Instant = true
		}
		var indXCh, indYCh, indWCh, indHCh ui.Float
		if hasTarget {
			indXCh = ui.Spring(c, targetX, sp)
			indYCh = ui.Spring(c, targetY, sp)
			indWCh = ui.Spring(c, targetW, sp)
			indHCh = ui.Spring(c, targetH, sp)
		}
		indX, indY, indW, indH := indXCh.Value(), indYCh.Value(), indWCh.Value(), indHCh.Value()

		if o.Orientation == focus.Vertical {
			root = ui.Col(c)
		} else {
			root = ui.Row(c)
		}

		var groupStates input.AccessStates
		switch o.Orientation {
		case focus.Vertical:
			groupStates |= input.AccessVertical
		case focus.Horizontal:
			groupStates |= input.AccessHorizontal
		default:
			groupStates |= input.AccessHorizontal | input.AccessVertical
		}
		if o.Disabled {
			groupStates |= input.AccessDisabled
		}

		root = root.
			Disabled(o.Disabled).
			Access(ui.Access{
				Role:        input.RoleRadioGroup,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
				DescribedBy: o.DescribedBy,
				States:      groupStates,
			}).
			OnLayout(func(bounds, _ geom.RectF) {
				ctrl.rootBounds = bounds
				ctrl.hasRootBounds = true
				ctrl.syncTarget()
			})

		root.Body(func() {
			ind := ui.Box(c).
				Float().
				PassThrough().
				TransformOrigin(0, 0)
			if hasTarget {
				sx := indWCh.Mul(c, 1/max(targetW, 1e-4))
				sy := indHCh.Mul(c, 1/max(targetH, 1e-4))
				ind = ind.Pos(0, 0).Size(ui.Px(targetW), ui.Px(targetH)).
					BindTranslate(indXCh, indYCh).
					BindScaleXY(sx, sy)
			} else {
				ind = ind.Pos(0, 0).Size(ui.Px(0), ui.Px(0)).Collapsed()
			}

			roving := ctrl.roving
			roving.Begin(count)
			for i := 0; i < count; i++ {
				roving.Register(i, nil, isItemDisabled(i))
			}

			selectIndex := func(idx int) {
				if isItemDisabled(idx) {
					return
				}
				next := items[idx]
				changed := next != activeState.Peek()
				activeState.Set(next)
				roving.SetActive(idx)
				if changed && o.OnChange != nil {
					o.OnChange(next)
				}
			}

			renderItems := func(itemRender func(c *ui.Ctx, h ui.Handle, item T, st SegmentedItemState)) {
				if itemRender == nil {
					return
				}
				for i, itemVal := range items {
					idx := i
					item := itemVal
					dis := isItemDisabled(idx)
					sel := idx == activeIdx
					foc := idx == focusedIdx
					lbl := resolveTabLabel(item, o.ItemLabel)
					var testID string
					if o.ItemTestID != nil {
						testID = o.ItemTestID(item)
					}

					var states input.AccessStates
					if dis {
						states |= input.AccessDisabled
					} else {
						states |= input.AccessFocusable
					}
					states |= input.AccessSegment
					if sel {
						states |= input.AccessChecked
					}

					ui.Key(c, idx, func() {
						itemRef := ui.UseRef(c)
						h := ui.Row(c).Ref(itemRef)
						roving.Register(idx, itemRef, dis)

						h = h.
							Focusable().
							Disabled(dis).
							TabIndex(roving.TabIndex(c, idx)).
							OnFocus(func(bool) {
								roving.SetActive(idx)
								ctrl.focusedIdx.Set(idx)
							}).
							OnBlur(func() {
								if ctrl.focusedIdx.Peek() == idx {
									ctrl.focusedIdx.Set(-1)
								}
							}).
							Access(ui.Access{
								Role:     input.RoleRadio,
								Label:    lbl,
								TestID:   testID,
								States:   states,
								Actions:  input.ActionPress,
								PosInSet: idx + 1,
								SetSize:  count,
								OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
									if !dis && kind == input.AccessPress {
										roving.FocusItem(idx)
										selectIndex(idx)
										return true
									}
									return false
								},
							}).
							OnClick(func(*ui.InputEvent) {
								if !dis {
									roving.FocusItem(idx)
									selectIndex(idx)
								}
							}).
							OnKeyDown(func(ev *ui.InputEvent) {
								if o.Disabled {
									return
								}
								if nxt, moved := roving.HandleKey(c, idx, ev); moved {
									selectIndex(nxt)
									return
								}
								if !dis && (ev.Key == input.KeyEnter || ev.Key == input.KeySpace) {
									selectIndex(idx)
									ev.StopPropagation()
									return
								}
							}).
							OnLayout(func(bounds, _ geom.RectF) {
								if idx < len(ctrl.itemBounds) {
									ctrl.itemBounds[idx] = bounds
									ctrl.hasItemBounds[idx] = true
									if idx == ctrl.curActiveIdx {
										ctrl.syncTarget()
									}
								}
							})
						if !dis {
							h = h.Cursor(input.CursorPointer)
						}

						itemRender(c, h, item, SegmentedItemState{
							Selected: sel,
							Focused:  foc,
							Disabled: dis,
							Index:    idx,
							Count:    count,
						})
					})
				}
			}

			if render != nil {
				render(c, SegmentedParts[T]{
					Root:         root,
					Indicator:    ind,
					IndicatorX:   indX,
					IndicatorY:   indY,
					IndicatorW:   indW,
					IndicatorH:   indH,
					HasIndicator: hasTarget,
					Active:       activeVal,
					RenderItems:  renderItems,
				})
			} else {
				renderItems(func(c *ui.Ctx, h ui.Handle, item T, _ SegmentedItemState) {})
			}
		})
	})

	return root
}
