package collection

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TreeNodeState describes the live hierarchy and interaction state of a visible
// node passed to TreeView's renderNode callback.
type TreeNodeState[T any] struct {
	Level       int // 1-based ARIA level
	PosInSet    int // 1-based position within sibling set
	SetSize     int // number of siblings at this level
	Expandable  bool
	Expanded    bool
	Selected    bool
	Focused     bool
	Disabled    bool
	HasChildren bool
}

// TreeState holds reactive expansion, selection, roving focus, and typeahead
// state for a TreeView.
type TreeState[T comparable] struct {
	Expanded  map[T]bool
	Selection *focus.SelectionModel[T]
	Roving    *focus.RovingController
	Typeahead focus.Typeahead
	ver       *ui.State[uint64]

	reveal    T
	hasReveal bool
}

// NewTreeState constructs a reactive TreeState with the given selection mode
// and optional initially expanded items.
func NewTreeState[T comparable](mode focus.SelectionMode, initialExpanded ...T) *TreeState[T] {
	exp := make(map[T]bool, len(initialExpanded))
	for _, item := range initialExpanded {
		exp[item] = true
	}
	return &TreeState[T]{
		Expanded:  exp,
		Selection: focus.NewSelectionModel[T](mode),
		Roving:    focus.NewRovingController(focus.RovingOpts{Orientation: focus.Vertical}),
		ver:       ui.NewState(uint64(0)),
	}
}

func (s *TreeState[T]) bump() {
	if s != nil && s.ver != nil {
		s.ver.Set(s.ver.Peek() + 1)
	}
}

// Reveal asks the next TreeView build to scroll item into view (virtualized trees
// adjust the ScrollState offset; plain trees reveal the row through its scroll
// ancestors). Ancestors of item must already be expanded. The request stays pending
// until item is part of the visible projection and, for virtualized trees without a
// fixed ViewportHeight, until the viewport has been measured. It schedules a rebuild.
func (s *TreeState[T]) Reveal(item T) {
	if s == nil {
		return
	}
	s.reveal, s.hasReveal = item, true
	s.bump()
}

// Version subscribes the current ui.Scope to tree expansion changes.
func (s *TreeState[T]) Version(c *ui.Ctx) uint64 {
	if s == nil || s.ver == nil {
		return 0
	}
	if c == nil {
		return s.ver.Peek()
	}
	return s.ver.Get(c)
}

// IsExpanded reports whether item is currently expanded.
func (s *TreeState[T]) IsExpanded(item T) bool {
	if s == nil || s.Expanded == nil {
		return false
	}
	return s.Expanded[item]
}

// Expand marks item expanded if not already expanded.
func (s *TreeState[T]) Expand(item T) bool {
	if s == nil {
		return false
	}
	if s.Expanded == nil {
		s.Expanded = make(map[T]bool)
	}
	if s.Expanded[item] {
		return false
	}
	s.Expanded[item] = true
	s.bump()
	return true
}

// Collapse marks item collapsed if currently expanded.
func (s *TreeState[T]) Collapse(item T) bool {
	if s == nil || s.Expanded == nil || !s.Expanded[item] {
		return false
	}
	delete(s.Expanded, item)
	s.bump()
	return true
}

// Toggle flips the expanded state of item and returns the new state.
func (s *TreeState[T]) Toggle(item T) bool {
	if s == nil {
		return false
	}
	if s.IsExpanded(item) {
		s.Collapse(item)
		return false
	}
	s.Expand(item)
	return true
}

// ExpandAll recursively expands all nodes reachable from roots via getChildren.
func (s *TreeState[T]) ExpandAll(roots []T, getChildren func(T) []T) {
	if s == nil || getChildren == nil {
		return
	}
	if s.Expanded == nil {
		s.Expanded = make(map[T]bool)
	}
	seen := make(map[T]bool)
	changed := false
	var walk func(items []T)
	walk = func(items []T) {
		for _, it := range items {
			if seen[it] {
				continue
			}
			seen[it] = true
			kids := getChildren(it)
			if len(kids) > 0 {
				if !s.Expanded[it] {
					s.Expanded[it] = true
					changed = true
				}
				walk(kids)
			}
		}
	}
	walk(roots)
	if changed {
		s.bump()
	}
}

// CollapseAll collapses all expanded nodes.
func (s *TreeState[T]) CollapseAll() {
	if s == nil || len(s.Expanded) == 0 {
		return
	}
	clear(s.Expanded)
	s.bump()
}

// TreeOpts configures a headless WAI-ARIA TreeView with optional pull-based
// ui.Viewport virtualization when Scroll and RowHeight are provided.
type TreeOpts[T comparable] struct {
	GetChildren    func(T) []T
	IsExpandable   func(T) bool
	ItemLabel      func(T) string
	ItemDisabled   func(T) bool
	ItemTestID     func(T) string
	Scroll         *ui.ScrollState
	RowHeight      float32
	ViewportHeight float32
	Overscan       int
	Disabled       bool
	SelectionMode  focus.SelectionMode
	Loop           bool
	TypeaheadReset time.Duration
	Label          string
	Description    string
	TestID         string
	OnActivate     func(T)
	OnChange       func([]T)
	OnExpandChange func(T, bool)
}

type flatTreeNode[T comparable] struct {
	item       T
	parentFlat int
	level      int
	posInSet   int
	setSize    int
	expandable bool
	expanded   bool
	disabled   bool
	hasKids    bool
}

var treeSyncKey = ui.NewContext[uint64](0)

type treeController[T comparable] struct {
	fallbackState    *TreeState[T]
	focusedRef       *ui.State[*ui.Ref]
	flatBuf          []flatTreeNode[T]
	orderedBuf       []T
	mountedRefs      map[int]*ui.Ref
	pendingFocusIdx  int
	pendingRevealIdx int
	rowGen           uint64
}

func flattenVisibleTree[T comparable](
	roots []T,
	st *TreeState[T],
	o TreeOpts[T],
	dst []flatTreeNode[T],
) []flatTreeNode[T] {
	dst = dst[:0]
	seen := make(map[T]bool, len(roots)*2)
	var walk func(nodes []T, parentFlat int, level int)
	walk = func(nodes []T, parentFlat int, level int) {
		if level > 256 || len(nodes) == 0 {
			return
		}
		setSize := len(nodes)
		for i, item := range nodes {
			if seen[item] {
				continue
			}
			seen[item] = true
			var kids []T
			if o.GetChildren != nil {
				kids = o.GetChildren(item)
			}
			hasKids := len(kids) > 0
			expandable := hasKids || (o.IsExpandable != nil && o.IsExpandable(item))
			expanded := expandable && st.IsExpanded(item)
			dis := o.Disabled || (o.ItemDisabled != nil && o.ItemDisabled(item))
			myIdx := len(dst)
			dst = append(dst, flatTreeNode[T]{
				item:       item,
				parentFlat: parentFlat,
				level:      level,
				posInSet:   i + 1,
				setSize:    setSize,
				expandable: expandable,
				expanded:   expanded,
				disabled:   dis,
				hasKids:    hasKids,
			})
			if expanded && hasKids {
				walk(kids, myIdx, level+1)
			}
		}
	}
	walk(roots, -1, 1)
	return dst
}

// TreeView renders a headless WAI-ARIA TreeView with flattened visible-node
// projection, roving focus, typeahead search, full keyboard navigation
// (ArrowUp/Down/Left/Right, Home/End, PageUp/PageDown, *, Enter/Space), and
// pull-based ui.Viewport virtualization when Scroll and RowHeight are provided.
func TreeView[T comparable](
	c *ui.Ctx,
	roots []T,
	state *TreeState[T],
	renderNode func(c *ui.Ctx, h ui.Handle, item T, st TreeNodeState[T]),
	opts ...TreeOpts[T],
) ui.Handle {
	var o TreeOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}

	virtualized := o.Scroll != nil && o.RowHeight > 0
	selMode := o.SelectionMode
	if state != nil && state.Selection != nil {
		selMode = state.Selection.Mode()
	}
	treeStates := input.AccessVertical
	if selMode == focus.SelectionMultiple {
		treeStates |= input.AccessMultiselectable
	}
	if o.Disabled {
		treeStates |= input.AccessDisabled
	}

	root := ui.Col(c).
		Disabled(o.Disabled).
		Access(ui.Access{
			Role:        input.RoleTree,
			Label:       o.Label,
			Description: o.Description,
			TestID:      o.TestID,
			States:      treeStates,
		})

	if !virtualized && o.Scroll != nil {
		root = root.Clip(ui.ClipRect).Scroll(ui.ScrollOpts{State: o.Scroll, Axes: ui.ScrollVertical})
	}

	root.Body(func() {
		ui.Boundary(c, func(c *ui.Ctx) {
			ctrl := ui.Use(c, func() *treeController[T] {
				return &treeController[T]{
					focusedRef:       ui.NewState[*ui.Ref](nil),
					mountedRefs:      make(map[int]*ui.Ref, 32),
					pendingFocusIdx:  -1,
					pendingRevealIdx: -1,
				}
			})

			st := state
			if st == nil {
				if ctrl.fallbackState == nil {
					ctrl.fallbackState = NewTreeState[T](o.SelectionMode)
				}
				st = ctrl.fallbackState
			}
			if st.Roving == nil {
				st.Roving = focus.NewRovingController(focus.RovingOpts{Orientation: focus.Vertical})
			}
			if st.Selection == nil {
				st.Selection = focus.NewSelectionModel[T](o.SelectionMode)
			}
			if o.TypeaheadReset > 0 {
				st.Typeahead.ResetDelay = o.TypeaheadReset
			}

			rovingOpts := focus.RovingOpts{
				Orientation: focus.Vertical,
				Loop:        o.Loop,
			}
			st.Roving.SetOpts(rovingOpts)

			_ = st.Version(c)

			sel := st.Selection
			selMode = sel.Mode()

			flat := flattenVisibleTree(roots, st, o, ctrl.flatBuf)
			ctrl.flatBuf = flat
			count := len(flat)

			ordered := ctrl.orderedBuf[:0]
			for i := range flat {
				ordered = append(ordered, flat[i].item)
			}
			ctrl.orderedBuf = ordered

			revealIdx := -1
			if st.hasReveal {
				for i := range flat {
					if flat[i].item == st.reveal {
						revealIdx = i
						break
					}
				}
				if revealIdx >= 0 {
					st.hasReveal = false
					if virtualized {
						if _, vpH := o.Scroll.ViewportSize(); o.ViewportHeight > 0 || vpH > 0 {
							scrollRowIntoView(o.Scroll, revealIdx, o.RowHeight, o.ViewportHeight)
							ctrl.pendingRevealIdx = -1
						} else {
							ctrl.pendingRevealIdx = revealIdx
						}
						revealIdx = -1
					}
				}
			}

			labelAt := func(i int) string {
				if i < 0 || i >= count {
					return ""
				}
				return resolveItemLabel(flat[i].item, o.ItemLabel)
			}
			disabledAt := func(i int) bool {
				if i < 0 || i >= count {
					return true
				}
				return flat[i].disabled
			}
			if virtualized {
				st.Roving.BeginVirtual(count, disabledAt)
			} else {
				st.Roving.Begin(count)
				for i := range count {
					st.Roving.Register(i, nil, flat[i].disabled)
				}
			}
			notifySelection := func() {
				if o.OnChange != nil {
					o.OnChange(sel.Items())
				}
			}

			focusAndScrollNode := func(targetIdx int) {
				if !virtualized {
					st.Roving.FocusItem(targetIdx)
					st.Roving.RefAt(targetIdx).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
					return
				}
				scrollRowIntoView(o.Scroll, targetIdx, o.RowHeight, o.ViewportHeight)
				st.Roving.SetActive(targetIdx)
				if ref := ctrl.mountedRefs[targetIdx]; ref != nil && ref.Key() != 0 {
					ref.Focus()
				} else {
					ctrl.pendingFocusIdx = targetIdx
				}
			}

			buildTreeRow := func(tc *ui.Ctx, idx int) {
				if renderNode == nil {
					return
				}
				if virtualized {
					_ = ui.Read(tc, treeSyncKey)
				}
				nd := flat[idx]
				lbl := labelAt(idx)
				var itemTestID string
				if o.ItemTestID != nil {
					itemTestID = o.ItemTestID(nd.item)
				}

				baseStates := input.AccessStates(0)
				if nd.disabled {
					baseStates |= input.AccessDisabled
				} else {
					baseStates |= input.AccessFocusable
				}
				if selMode != focus.SelectionNone && !nd.disabled {
					baseStates |= input.AccessSelectable
				}
				if nd.expandable {
					baseStates |= input.AccessExpandable
					if nd.expanded {
						baseStates |= input.AccessExpanded
					}
				}

				var actions input.AccessActions
				if !nd.disabled {
					actions = input.ActionPress
					if nd.expandable {
						actions |= input.ActionExpand | input.ActionCollapse
					}
				}

				setExpanded := func(want bool) {
					if nd.disabled || !nd.expandable {
						return
					}
					var changed bool
					if want {
						changed = st.Expand(nd.item)
					} else {
						changed = st.Collapse(nd.item)
					}
					if changed && o.OnExpandChange != nil {
						o.OnExpandChange(nd.item, want)
					}
				}

				ui.Key(tc, nd.item, func() {
					buildRowScope := func(tc *ui.Ctx) {
						var selected bool
						if selMode != focus.SelectionNone {
							_ = st.Selection.Version(tc)
							selected = sel.IsSelected(nd.item)
						}
						states := baseStates
						if selected {
							states |= input.AccessSelected | input.AccessChecked
						}
						itemRef := ui.UseRef(tc)
						h := ui.Row(tc).Ref(itemRef)
						if virtualized {
							trackMountedRef(tc, ctrl.mountedRefs, idx, itemRef)
							if ctrl.pendingFocusIdx == idx {
								ctrl.pendingFocusIdx = -1
								itemRef.Focus()
							}
						} else {
							st.Roving.Register(idx, itemRef, nd.disabled)
						}
						focusedRef := ctrl.focusedRef.Get(tc)
						focused := focusedRef != nil && focusedRef == itemRef
						h = h.
							Focusable().
							TabIndex(st.Roving.TabIndex(tc, idx)).
							Disabled(nd.disabled).
							Access(ui.Access{
								Role:     input.RoleTreeItem,
								Label:    lbl,
								TestID:   itemTestID,
								Level:    nd.level,
								PosInSet: nd.posInSet,
								SetSize:  nd.setSize,
								States:   states,
								Actions:  actions,
								OnAction: func(kind input.AccessActionKind, _ input.AccessActionEvent) bool {
									if nd.disabled {
										return false
									}
									switch kind {
									case input.AccessPress:
										focusAndScrollNode(idx)
										if selMode != focus.SelectionNone {
											sel.Select(nd.item)
											notifySelection()
										}
										if o.OnActivate != nil {
											o.OnActivate(nd.item)
										}
										return true
									case input.AccessExpand:
										if nd.expandable {
											setExpanded(true)
											return true
										}
									case input.AccessCollapse:
										if nd.expandable {
											setExpanded(false)
											return true
										}
									}
									return false
								},
							}).
							OnFocus(func(bool) {
								st.Roving.SetActive(idx)
								ctrl.focusedRef.Set(itemRef)
							}).
							OnBlur(func() {
								if ctrl.focusedRef.Peek() == itemRef {
									ctrl.focusedRef.Set(nil)
								}
							}).
							Input(func() ui.Input {
								var downMods input.Modifiers
								return ui.Input{
									OnPointerDown: func(ev *ui.InputEvent) {
										downMods = ev.Mods
									},
									OnClick: func(ev *ui.InputEvent) {
										mods := ev.Mods | downMods
										downMods = 0
										if nd.disabled {
											return
										}
										focusAndScrollNode(idx)
										if selMode != focus.SelectionNone {
											if sel.HandleClick(ordered, nd.item, mods, o.ItemDisabled) {
												notifySelection()
											}
										}
										if ev.Clicks >= 2 {
											if o.OnActivate != nil {
												o.OnActivate(nd.item)
											} else if nd.expandable {
												setExpanded(!nd.expanded)
											}
										}
									},
								}
							}()).
							OnKeyDown(func(ev *ui.InputEvent) {
								if nd.disabled {
									return
								}
								shift := ev.Mods&input.ModShift != 0
								cmd := ev.Mods&(input.ModCtrl|input.ModSuper) != 0

								// '*' expands all expandable siblings at the same level.
								if ev.Text == "*" || (ev.Key == input.Key8 && shift) {
									for si := range flat {
										sib := flat[si]
										if sib.parentFlat == nd.parentFlat && sib.expandable && !sib.disabled {
											if st.Expand(sib.item) && o.OnExpandChange != nil {
												o.OnExpandChange(sib.item, true)
											}
										}
									}
									ev.StopPropagation()
									return
								}

								switch ev.Key {
								case input.KeyRight:
									if nd.expandable && !nd.expanded {
										setExpanded(true)
									} else if nd.expandable && nd.expanded {
										// Move focus to first enabled direct child.
										for ci := idx + 1; ci < count; ci++ {
											if flat[ci].parentFlat == idx && !flat[ci].disabled {
												focusAndScrollNode(ci)
												break
											}
											if flat[ci].level <= nd.level {
												break
											}
										}
									}
									ev.StopPropagation()
									return

								case input.KeyLeft:
									if nd.expandable && nd.expanded {
										setExpanded(false)
									} else if nd.parentFlat >= 0 && !flat[nd.parentFlat].disabled {
										focusAndScrollNode(nd.parentFlat)
									}
									ev.StopPropagation()
									return
								}

								if nxt, moved := st.Roving.HandleKey(tc, idx, ev); moved {
									focusAndScrollNode(nxt)
									if shift && selMode == focus.SelectionMultiple {
										sel.SelectRange(ordered, flat[nxt].item, o.ItemDisabled)
										notifySelection()
									}
									return
								}

								switch ev.Key {
								case input.KeyA:
									if cmd && selMode == focus.SelectionMultiple {
										sel.SelectAll(ordered, o.ItemDisabled)
										notifySelection()
										ev.StopPropagation()
									}
								case input.KeySpace:
									if selMode == focus.SelectionMultiple {
										if shift {
											sel.SelectRange(ordered, nd.item, o.ItemDisabled)
										} else {
											sel.Toggle(nd.item)
										}
										notifySelection()
									} else if selMode == focus.SelectionSingle {
										sel.Select(nd.item)
										notifySelection()
									}
									if o.OnActivate != nil && selMode != focus.SelectionMultiple {
										o.OnActivate(nd.item)
									}
									ev.StopPropagation()
								case input.KeyEnter:
									if selMode == focus.SelectionMultiple {
										if shift {
											sel.SelectRange(ordered, nd.item, o.ItemDisabled)
										} else if cmd {
											sel.Toggle(nd.item)
										} else {
											sel.Select(nd.item)
										}
										notifySelection()
									} else if selMode == focus.SelectionSingle {
										sel.Select(nd.item)
										notifySelection()
									}
									if o.OnActivate != nil {
										o.OnActivate(nd.item)
									}
									ev.StopPropagation()
								default:
									if match, ok := st.Typeahead.MatchKey(ev, count, idx, labelAt, disabledAt); ok {
										focusAndScrollNode(match)
										ev.StopPropagation()
									}
								}
							})

						if !nd.disabled {
							h = h.Cursor(input.CursorPointer)
						}

						renderNode(tc, h, nd.item, TreeNodeState[T]{
							Level:       nd.level,
							PosInSet:    nd.posInSet,
							SetSize:     nd.setSize,
							Expandable:  nd.expandable,
							Expanded:    nd.expanded,
							Selected:    selected,
							Focused:     focused,
							Disabled:    nd.disabled,
							HasChildren: nd.hasKids,
						})
					}
					if virtualized {
						buildRowScope(tc)
					} else {
						ui.Boundary(tc, buildRowScope)
					}
				})
			}

			if renderNode == nil {
				return
			}
			if virtualized {
				ctrl.rowGen++
				var vpOpts ui.ViewportOpts
				if o.Overscan > 0 {
					vpOpts.Overscan = float32(o.Overscan) * o.RowHeight
				}
				src := ui.FixedViewportSource(count, o.RowHeight, buildTreeRow)
				ui.Provide(c, treeSyncKey, ctrl.rowGen, func() {
					vpH := ui.Viewport(c, o.Scroll, src, vpOpts)
					if o.ViewportHeight > 0 {
						vpH = vpH.MinH(ui.Px(o.ViewportHeight))
					}
					if ctrl.pendingRevealIdx >= 0 {
						target := ctrl.pendingRevealIdx
						vpH = vpH.OnLayout(func(bounds, _ geom.RectF) {
							if bounds.H > 0 && ctrl.pendingRevealIdx == target {
								ctrl.pendingRevealIdx = -1
								scrollRowIntoView(o.Scroll, target, o.RowHeight, float32(bounds.H))
							}
						})
					}
				})
				return
			}
			ui.Col(c).Size(ui.Fill, ui.Hug).Body(func() {
				for i := range flat {
					buildTreeRow(c, i)
				}
			})
			if revealIdx >= 0 {
				st.Roving.RefAt(revealIdx).ScrollIntoView(ui.ScrollIntoOpts{Margin: ui.PadAll(4)})
			}
		})
	})

	return root
}
