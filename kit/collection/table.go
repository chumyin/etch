package collection

import (
	"slices"

	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// SortDir specifies the column sort direction for Table headers.
type SortDir uint8

const (
	SortNone SortDir = iota
	SortAsc
	SortDesc
)

// TableColumn describes a column definition for a headless Table.
type TableColumn[T any] struct {
	ID        string
	Label     string
	Width     float32
	MinWidth  float32
	MaxWidth  float32
	Sortable  bool
	Resizable bool
}

// TableState holds reactive sort, column width, row selection, and data version
// state for a Table.
type TableState struct {
	SortColumn *ui.State[string]
	SortDir    *ui.State[SortDir]
	ColWidths  *ui.State[[]float32]
	Selection  *focus.SelectionModel[int]
	Version    *ui.State[uint64]
}

// NewTableState creates a reactive TableState seeded from cols and selection mode.
func NewTableState[T any](cols []TableColumn[T], mode focus.SelectionMode) *TableState {
	widths := make([]float32, len(cols))
	for i, col := range cols {
		widths[i] = clampColWidth(defaultColWidth(col.Width), col)
	}
	return &TableState{
		SortColumn: ui.NewState(""),
		SortDir:    ui.NewState(SortNone),
		ColWidths:  ui.NewState(widths),
		Selection:  focus.NewSelectionModel[int](mode),
		Version:    ui.NewState(uint64(0)),
	}
}

// BumpVersion increments Version so virtualized table rows refresh cleanly.
func (s *TableState) BumpVersion() {
	if s != nil && s.Version != nil {
		s.Version.Set(s.Version.Peek() + 1)
	}
}

// SetSort updates SortColumn and SortDir and bumps Version.
func (s *TableState) SetSort(colID string, dir SortDir) {
	if s == nil {
		return
	}
	if s.SortColumn != nil {
		s.SortColumn.Set(colID)
	}
	if s.SortDir != nil {
		s.SortDir.Set(dir)
	}
	s.BumpVersion()
}

// TableHeaderCellParts passes pre-wired header cell and resize handles to renderHeader.
type TableHeaderCellParts[T any] struct {
	Handle       ui.Handle
	Column       TableColumn[T]
	ColIndex     int
	SortDir      SortDir
	Width        float32
	ResizeHandle ui.Handle
}

// TableRowParts exposes live row handle, data, selection, and column widths.
type TableRowParts[T any] struct {
	Handle    ui.Handle
	Row       T
	RowIndex  int
	Selected  bool
	ColWidths []float32
}

// TableOpts configures a headless Table or interactive Grid.
type TableOpts[T any] struct {
	Scroll         *ui.ScrollState
	RowHeight      float32
	ViewportHeight float32
	Overscan       int
	GridMode       bool
	Label          string
	Description    string
	TestID         string
	OnSort         func(colID string, dir SortDir)
	OnResize       func(colID string, width float32)
	OnResizeEnd    func(colID string, width float32)
	OnRowClick     func(idx int, row T)
	OnActivate     func(idx int, row T)
	AccessRow      func(idx int, row T) string
	RowTestID      func(idx int, row T) string
	RenderRow      func(c *ui.Ctx, p TableRowParts[T], renderCells func())
}

type tableController[T any] struct {
	fallbackState   *TableState
	resizeActive    bool
	resizeCol       int
	resizeStartX    float32
	resizeStartW    float32
	anchorRow       int
	hasAnchor       bool
	cellRefs        []*ui.Ref
	mountedCells    map[uint64]*ui.Ref
	pendingFocusRow int
	pendingFocusCol int
}

func defaultColWidth(w float32) float32 {
	if w <= 0 {
		return 120
	}
	return w
}

func clampColWidth[T any](w float32, col TableColumn[T]) float32 {
	minW := col.MinWidth
	if minW <= 0 {
		minW = 32
	}
	if w < minW {
		w = minW
	}
	if col.MaxWidth > 0 && w > col.MaxWidth {
		w = col.MaxWidth
	}
	return w
}

func nextSortDir(curCol string, curDir SortDir, colID string) SortDir {
	if curCol != colID {
		return SortAsc
	}
	switch curDir {
	case SortNone:
		return SortAsc
	case SortAsc:
		return SortDesc
	default:
		return SortNone
	}
}

// Table renders a headless, WAI-ARIA compliant Table (or Grid when GridMode is
// true) with sortable headers, pointer-capture resizable columns, single/multi
// row selection, and optional VirtualList body virtualization when Scroll and
// RowHeight > 0 are provided.
func Table[T any](
	c *ui.Ctx,
	rows []T,
	cols []TableColumn[T],
	state *TableState,
	renderHeader func(c *ui.Ctx, p TableHeaderCellParts[T]),
	renderCell func(c *ui.Ctx, h ui.Handle, row T, rowIdx int, col TableColumn[T], colIdx int),
	opts ...TableOpts[T],
) ui.Handle {
	var o TableOpts[T]
	if len(opts) > 0 {
		o = opts[0]
	}

	var root ui.Handle
	ui.ScopeWhen(c, true, func(c *ui.Ctx) {
		ctrl := ui.Use(c, func() *tableController[T] {
			return &tableController[T]{
				anchorRow:       -1,
				mountedCells:    make(map[uint64]*ui.Ref, 64),
				pendingFocusRow: -1,
				pendingFocusCol: -1,
			}
		})

		st := state
		if st == nil {
			if ctrl.fallbackState == nil {
				ctrl.fallbackState = NewTableState(cols, focus.SelectionSingle)
			}
			st = ctrl.fallbackState
		}

		var sortCol string
		if st.SortColumn != nil {
			sortCol = st.SortColumn.Get(c)
		}
		var sortDir SortDir
		if st.SortDir != nil {
			sortDir = st.SortDir.Get(c)
		}
		var colWidths []float32
		if st.ColWidths != nil {
			colWidths = st.ColWidths.Get(c)
		}
		var ver uint64
		if st.Version != nil {
			ver = st.Version.Get(c)
		}
		if st.Selection != nil {
			_ = st.Selection.Version(c)
		}

		widths := make([]float32, len(cols))
		for i, col := range cols {
			w := defaultColWidth(col.Width)
			if i < len(colWidths) && colWidths[i] > 0 {
				w = colWidths[i]
			}
			widths[i] = clampColWidth(w, col)
		}

		role := input.RoleTable
		if o.GridMode {
			role = input.RoleGrid
		}
		var tableStates input.AccessStates
		if st.Selection != nil && st.Selection.Mode() == focus.SelectionMultiple {
			tableStates |= input.AccessMultiselectable
		}

		root = ui.Col(c).
			Access(ui.Access{
				Role:        role,
				Label:       o.Label,
				Description: o.Description,
				TestID:      o.TestID,
				RowCount:    1 + len(rows),
				ColCount:    len(cols),
				States:      tableStates,
			})

		toggleSort := func(col TableColumn[T]) {
			if !col.Sortable {
				return
			}
			curCol := ""
			if st.SortColumn != nil {
				curCol = st.SortColumn.Peek()
			}
			curDir := SortNone
			if st.SortDir != nil {
				curDir = st.SortDir.Peek()
			}
			nextDir := nextSortDir(curCol, curDir, col.ID)
			nextCol := col.ID
			if nextDir == SortNone {
				nextCol = ""
			}
			st.SetSort(nextCol, nextDir)
			if o.OnSort != nil {
				o.OnSort(col.ID, nextDir)
			}
		}

		virtualized := o.Scroll != nil && o.RowHeight > 0
		if o.GridMode && !virtualized {
			needCells := len(rows) * len(cols)
			if cap(ctrl.cellRefs) < needCells {
				ctrl.cellRefs = make([]*ui.Ref, needCells)
			} else {
				ctrl.cellRefs = ctrl.cellRefs[:needCells]
			}
		}

		root.Body(func() {
			// Header row (ARIA RowIndex 1)
			ui.Row(c).
				Access(ui.Access{
					Role:     input.RoleRow,
					RowIndex: 1,
				}).
				Body(func() {
					for ci, colVal := range cols {
						colIdx := ci
						col := colVal
						w := widths[colIdx]
						colSortDir := SortNone
						if sortCol == col.ID {
							colSortDir = sortDir
						}

						ui.Key(c, colIdx, func() {
							colSlot := ui.Row(c).Size(ui.Px(w), ui.Hug)
							colSlot.Body(func() {
								var hdrStates input.AccessStates
								var hdrActions input.AccessActions
								if col.Sortable {
									hdrStates |= input.AccessFocusable
									hdrActions |= input.ActionPress
								}
								switch colSortDir {
								case SortAsc:
									hdrStates |= input.AccessSortAscending
								case SortDesc:
									hdrStates |= input.AccessSortDescending
								}

								hdrH := ui.Row(c).
									Size(ui.Fill, ui.Hug).
									Access(ui.Access{
										Role:     input.RoleColumnHeader,
										Label:    col.Label,
										ColIndex: colIdx + 1,
										RowIndex: 1,
										States:   hdrStates,
										Actions:  hdrActions,
										OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
											if col.Sortable && kind == input.AccessPress {
												toggleSort(col)
												return true
											}
											return false
										},
									})

								if col.Sortable {
									hdrH = hdrH.
										Focusable().
										Cursor(input.CursorPointer).
										OnClick(func(*ui.InputEvent) {
											toggleSort(col)
										}).
										OnKeyDown(func(ev *ui.InputEvent) {
											if ev.Key == input.KeyEnter || ev.Key == input.KeySpace {
												toggleSort(col)
												ev.StopPropagation()
											}
										})
								}

								resizeH := ui.Box(c)
								if col.Resizable {
									applyColWidth := func(nw float32, ended bool) {
										next := slices.Clone(widths)
										next[colIdx] = nw
										if st.ColWidths != nil {
											st.ColWidths.Set(next)
										}
										st.BumpVersion()
										if o.OnResize != nil {
											o.OnResize(col.ID, nw)
										}
										if ended && o.OnResizeEnd != nil {
											o.OnResizeEnd(col.ID, nw)
										}
									}
									resizeH = resizeH.
										Size(ui.Px(6), ui.Fill).
										Focusable().
										Cursor(input.CursorResizeEW).
										Access(ui.Access{
											Role:   input.RoleSplitter,
											Label:  "Resize " + col.Label,
											States: input.AccessFocusable | input.AccessVertical,
										}).
										OnKeyDown(func(ev *ui.InputEvent) {
											step := float32(10)
											if ev.Mods&input.ModShift != 0 {
												step = 25
											}
											switch ev.Key {
											case input.KeyLeft:
												applyColWidth(clampColWidth(w-step, col), true)
												ev.StopPropagation()
											case input.KeyRight:
												applyColWidth(clampColWidth(w+step, col), true)
												ev.StopPropagation()
											}
										}).
										Input(ui.Input{
											Opaque: true,
											OnPointerDown: func(ev *ui.InputEvent) {
												if ev.Button != 0 {
													return
												}
												ctrl.resizeActive = true
												ctrl.resizeCol = colIdx
												ctrl.resizeStartX = ev.WindowX
												ctrl.resizeStartW = w
												ev.SetCapture()
												ev.StopPropagation()
											},
											OnPointerMove: func(ev *ui.InputEvent) {
												if !ctrl.resizeActive || ctrl.resizeCol != colIdx {
													return
												}
												dx := ev.WindowX - ctrl.resizeStartX
												applyColWidth(clampColWidth(ctrl.resizeStartW+dx, col), false)
											},
											OnPointerUp: func(ev *ui.InputEvent) {
												if ctrl.resizeActive && ctrl.resizeCol == colIdx {
													dx := ev.WindowX - ctrl.resizeStartX
													ctrl.resizeActive = false
													ev.ReleaseCapture()
													applyColWidth(clampColWidth(ctrl.resizeStartW+dx, col), true)
												}
											},
											OnPointerCancel: func(ev *ui.InputEvent) {
												if ctrl.resizeActive && ctrl.resizeCol == colIdx {
													ctrl.resizeActive = false
													ev.ReleaseCapture()
												}
											},
										})
								} else {
									resizeH = resizeH.Collapsed()
								}

								if renderHeader != nil {
									renderHeader(c, TableHeaderCellParts[T]{
										Handle:       hdrH,
										Column:       col,
										ColIndex:     colIdx,
										SortDir:      colSortDir,
										Width:        w,
										ResizeHandle: resizeH,
									})
								}
							})
						})
					}
				})

			selectRow := func(rowIdx int, mods input.Modifiers, clicks int) {
				row := rows[rowIdx]
				if st.Selection != nil && st.Selection.Mode() != focus.SelectionNone {
					switch {
					case mods&input.ModShift != 0 && st.Selection.Mode() == focus.SelectionMultiple:
						anc := rowIdx
						if ctrl.hasAnchor {
							anc = ctrl.anchorRow
						} else {
							ctrl.anchorRow = rowIdx
							ctrl.hasAnchor = true
						}
						lo, hi := anc, rowIdx
						if lo > hi {
							lo, hi = hi, lo
						}
						if hi-lo <= 10000 {
							batch := make([]int, hi-lo+1)
							for k := range batch {
								batch[k] = lo + k
							}
							st.Selection.SetSelected(batch...)
						} else {
							st.Selection.Select(rowIdx)
						}
					case mods&(input.ModCtrl|input.ModSuper) != 0 && st.Selection.Mode() == focus.SelectionMultiple:
						st.Selection.Toggle(rowIdx)
						ctrl.anchorRow = rowIdx
						ctrl.hasAnchor = true
					default:
						st.Selection.Select(rowIdx)
						ctrl.anchorRow = rowIdx
						ctrl.hasAnchor = true
					}
				}
				if o.OnRowClick != nil {
					o.OnRowClick(rowIdx, row)
				}
				if o.OnActivate != nil && clicks >= 2 {
					o.OnActivate(rowIdx, row)
				}
			}

			renderBodyRow := func(c *ui.Ctx, rowH ui.Handle, rowIdx int) {
				row := rows[rowIdx]
				selected := st.Selection != nil && st.Selection.IsSelected(rowIdx)
				var rowStates input.AccessStates
				if st.Selection != nil && st.Selection.Mode() != focus.SelectionNone {
					rowStates |= input.AccessSelectable
					if selected {
						rowStates |= input.AccessSelected | input.AccessChecked
					}
				}
				rowLabel := ""
				if o.AccessRow != nil {
					rowLabel = o.AccessRow(rowIdx, row)
				}
				rowTestID := ""
				if o.RowTestID != nil {
					rowTestID = o.RowTestID(rowIdx, row)
				}

				rowH = rowH.
					Access(ui.Access{
						Role:     input.RoleRow,
						Label:    rowLabel,
						TestID:   rowTestID,
						RowIndex: rowIdx + 2,
						States:   rowStates,
						Actions:  input.ActionPress,
						OnAction: func(kind input.AccessActionKind, _ input.SurfaceEvent) bool {
							if kind != input.AccessPress {
								return false
							}
							if st.Selection != nil {
								st.Selection.Select(rowIdx)
							}
							if o.OnRowClick != nil {
								o.OnRowClick(rowIdx, row)
							}
							return true
						},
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
								selectRow(rowIdx, mods, ev.Clicks)
							},
						}
					}())

				renderCells := func() {
					for ci, colVal := range cols {
						colIdx := ci
						col := colVal
						ui.Key(c, colIdx, func() {
							var cellH ui.Handle
							if o.GridMode {
								cellID := rowIdx*len(cols) + colIdx
								if !virtualized {
									cellRef := ui.UseRef(c)
									cellH = ui.Row(c).
										Ref(cellRef).
										Size(ui.Px(widths[colIdx]), ui.Hug).
										Focusable()
									ctrl.cellRefs[cellID] = cellRef
								} else {
									coord := (uint64(uint32(rowIdx)) << 32) | uint64(uint32(colIdx))
									cellRef := ctrl.mountedCells[coord]
									if cellRef == nil {
										cellRef = ui.NewRef()
										ctrl.mountedCells[coord] = cellRef
									}
									cellH = ui.Row(c).
										Ref(cellRef).
										Size(ui.Px(widths[colIdx]), ui.Fill).
										Focusable()
									if ctrl.pendingFocusRow == rowIdx && ctrl.pendingFocusCol == colIdx {
										ctrl.pendingFocusRow = -1
										ctrl.pendingFocusCol = -1
										cellRef.Focus()
									}
								}

								var cellStates input.AccessStates = input.AccessFocusable
								if selected {
									cellStates |= input.AccessSelected
								}
								cellH = cellH.
									Access(ui.Access{
										Role:     input.RoleCell,
										RowIndex: rowIdx + 2,
										ColIndex: colIdx + 1,
										States:   cellStates,
									}).
									OnKeyDown(func(ev *ui.InputEvent) {
										nextR, nextC := rowIdx, colIdx
										moved := false
										switch ev.Key {
										case input.KeyLeft:
											if colIdx > 0 {
												nextC--
												moved = true
											}
										case input.KeyRight:
											if colIdx+1 < len(cols) {
												nextC++
												moved = true
											}
										case input.KeyUp:
											if rowIdx > 0 {
												nextR--
												moved = true
											}
										case input.KeyDown:
											if rowIdx+1 < len(rows) {
												nextR++
												moved = true
											}
										case input.KeyHome:
											nextC = 0
											moved = true
										case input.KeyEnd:
											if len(cols) > 0 {
												nextC = len(cols) - 1
												moved = true
											}
										}
										if moved {
											if !virtualized {
												tid := nextR*len(cols) + nextC
												if tid >= 0 && tid < len(ctrl.cellRefs) && ctrl.cellRefs[tid] != nil {
													ctrl.cellRefs[tid].Focus()
													ev.StopPropagation()
												}
												return
											}
											if nextR != rowIdx && o.Scroll != nil && o.RowHeight > 0 {
												_, sy := o.Scroll.Offset()
												vpH := o.ViewportHeight
												if vpH <= 0 {
													_, vpH = o.Scroll.ViewportSize()
												}
												rowTop := float32(nextR) * o.RowHeight
												rowBot := rowTop + o.RowHeight
												if rowTop < sy {
													o.Scroll.ScrollTo(0, rowTop)
												} else if vpH > 0 && rowBot > sy+vpH {
													o.Scroll.ScrollTo(0, rowBot-vpH)
												}
											}
											if fref, ok := ctrl.mountedCells[(uint64(uint32(nextR))<<32)|uint64(uint32(nextC))]; ok && fref != nil {
												fref.Focus()
											} else {
												ctrl.pendingFocusRow = nextR
												ctrl.pendingFocusCol = nextC
											}
											ev.StopPropagation()
										}
									})
							} else {
								cellH = ui.Row(c).
									Size(ui.Px(widths[colIdx]), ui.Fill).
									Access(ui.Access{
										Role:     input.RoleCell,
										RowIndex: rowIdx + 2,
										ColIndex: colIdx + 1,
									})
								if !virtualized {
									cellH = cellH.H(ui.Hug)
								}
							}

							if renderCell != nil {
								renderCell(c, cellH, row, rowIdx, col, colIdx)
							}
						})
					}
				}
				if o.RenderRow != nil {
					o.RenderRow(c, TableRowParts[T]{
						Handle:    rowH,
						Row:       row,
						RowIndex:  rowIdx,
						Selected:  selected,
						ColWidths: widths,
					}, renderCells)
					return
				}
				rowH.Body(renderCells)
			}

			if virtualized {
				var axChild func(int) input.AccessNode
				if o.AccessRow != nil {
					axChild = func(idx int) input.AccessNode {
						lbl := ""
						if idx >= 0 && idx < len(rows) {
							lbl = o.AccessRow(idx, rows[idx])
						}
						return input.AccessNode{
							Role:     input.RoleRow,
							Label:    lbl,
							RowIndex: idx + 2,
						}
					}
				}
				ui.Key(c, "virt-body", func() {
					VirtualList(c, VirtualListOpts{
						Scroll:         o.Scroll,
						ItemCount:      len(rows),
						RowHeight:      o.RowHeight,
						ViewportHeight: o.ViewportHeight,
						Overscan:       o.Overscan,
						Version:        ver,
						Selection:      st.Selection,
						OnActivate: func(idx int) {
							if o.OnActivate != nil && idx >= 0 && idx < len(rows) {
								o.OnActivate(idx, rows[idx])
							}
						},
						AccessChild: axChild,
						RenderRow: func(c *ui.Ctx, h ui.Handle, rowIndex int) {
							renderBodyRow(c, h, rowIndex)
						},
					})
				})
				return
			}

			ui.Key(c, "static-body", func() {
				bodyCol := ui.Col(c)
				if o.Scroll != nil {
					bodyCol = bodyCol.Fill().Clip(ui.ClipRect).Scroll(ui.ScrollOpts{State: o.Scroll, Axes: ui.ScrollVertical})
				} else {
					bodyCol = bodyCol.Size(ui.Fill, ui.Hug)
				}
				bodyCol.Body(func() {
					for ri := range rows {
						rowIdx := ri
						ui.Key(c, rowIdx, func() {
							rowH := ui.Row(c).Size(ui.Hug, ui.Hug)
							renderBodyRow(c, rowH, rowIdx)
						})
					}
				})
			})
		})
	})

	return root
}
