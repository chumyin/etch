// Package pane provides pure headless layout-splitting and scrollable-viewport
// primitives built strictly on top of Etch's L2 ui and L0/sys APIs.
package pane

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/kit/focus"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// SashState describes the live interactive state of a SplitPane divider sash.
type SashState struct {
	Ratio     float32
	Dragging  bool
	Hovered   bool
	Focused   bool
	Collapsed bool
	Index     int
}

// SplitPaneOpts configures a headless SplitPane container and divider sash.
type SplitPaneOpts struct {
	Orientation  focus.Orientation
	MinFirst     float32
	MinSecond    float32
	MinRatio     float32
	MaxRatio     float32
	SashSize     float32
	Step         float32
	LargeStep    float32
	DefaultRatio float32
	Collapsible  bool
	Disabled     bool
	Label        string
	Description  string
	TestID       string
	DevStateKey  string
	OnChange     func(float32)
	OnDragEnd    func(float32)
}

type splitPaneDevSnapshot struct {
	Ratio      float32 `json:"ratio"`
	Collapsed  bool    `json:"collapsed,omitempty"`
	SavedRatio float32 `json:"saved_ratio,omitempty"`
}

type splitPaneState struct {
	extent         *ui.State[float32]
	extentVal      float32
	hovered        *ui.State[bool]
	focused        *ui.State[bool]
	dragState      *ui.State[bool]
	collapsed      *ui.State[bool]
	fallbackRatio  *ui.State[float32]
	savedRatio     float32
	dragging       bool
	startPos       float32
	startRatio     float32
	devKey         string
	devRatio       *ui.State[float32]
	devCollapsible bool
	devUnsub       func()
}

func (s *splitPaneState) Dispose() {
	if s.devUnsub != nil {
		s.devUnsub()
		s.devUnsub = nil
	}
	s.devKey = ""
	s.devRatio = nil
}

func (s *splitPaneState) syncDevState(key string, ratioState *ui.State[float32], collapsible bool) {
	s.devCollapsible = collapsible
	if key == "" && s.devUnsub == nil {
		return
	}
	if !etch.IsDev() {
		return
	}
	if s.devKey == key && s.devRatio == ratioState {
		return
	}
	if s.devUnsub != nil {
		s.devUnsub()
		s.devUnsub = nil
	}
	s.devKey = key
	s.devRatio = ratioState
	if key == "" || ratioState == nil {
		return
	}
	s.devUnsub = etch.OnReload("kit.split."+key,
		func() ([]byte, error) {
			return json.Marshal(splitPaneDevSnapshot{
				Ratio:      ratioState.Peek(),
				Collapsed:  s.collapsed.Peek(),
				SavedRatio: s.savedRatio,
			})
		},
		func(b []byte) error {
			var snap splitPaneDevSnapshot
			if err := json.Unmarshal(b, &snap); err != nil {
				return err
			}
			if math.IsNaN(float64(snap.Ratio)) || math.IsInf(float64(snap.Ratio), 0) {
				return nil
			}
			if !math.IsNaN(float64(snap.SavedRatio)) && !math.IsInf(float64(snap.SavedRatio), 0) && snap.SavedRatio > 0 {
				s.savedRatio = clamp01(snap.SavedRatio)
			}
			collapsed := snap.Collapsed && s.devCollapsible
			s.collapsed.Set(collapsed)
			if collapsed {
				ratioState.Set(0)
			} else {
				ratioState.Set(clamp01(snap.Ratio))
			}
			return nil
		},
	)
}

// SplitPane builds a two-pane resizable split container with a focusable,
// keyboard- and pointer-driven divider sash and full ARIA splitter semantics.
func SplitPane(
	c *ui.Ctx,
	ratio *ui.State[float32],
	renderFirst func(c *ui.Ctx, h ui.Handle),
	renderSecond func(c *ui.Ctx, h ui.Handle),
	renderSash func(c *ui.Ctx, h ui.Handle, st SashState),
	opts ...SplitPaneOpts,
) ui.Handle {
	var o SplitPaneOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	isVert := o.Orientation == focus.Vertical

	var root ui.Handle
	if isVert {
		root = ui.Col(c)
	} else {
		root = ui.Row(c)
	}
	if c == nil {
		return root
	}

	sashSize := o.SashSize
	if sashSize <= 0 {
		sashSize = 6
	}
	step := o.Step
	if step <= 0 {
		step = 0.02
	}
	largeStep := o.LargeStep
	if largeStep <= 0 {
		largeStep = 0.10
	}

	root.Body(func() {
		ui.ScopeWhen(c, true, func(c *ui.Ctx) {
			st := ui.Use(c, func() *splitPaneState {
				initRatio := float32(0.5)
				if o.DefaultRatio > 0 {
					initRatio = clamp01(o.DefaultRatio)
				}
				return &splitPaneState{
					extent:        ui.NewState[float32](0),
					hovered:       ui.NewState(false),
					focused:       ui.NewState(false),
					dragState:     ui.NewState(false),
					collapsed:     ui.NewState(false),
					fallbackRatio: ui.NewState(initRatio),
				}
			})

			ratioState := ratio
			if ratioState == nil {
				ratioState = st.fallbackRatio
			}
			st.syncDevState(o.DevStateKey, ratioState, o.Collapsible)

			rawRatio := ratioState.Get(c)
			ext := st.extent.Get(c)
			hovered := st.hovered.Get(c)
			focused := st.focused.Get(c)
			dragging := st.dragState.Get(c)
			isCollapsed := st.collapsed.Get(c)

			if isCollapsed && rawRatio > 0 {
				isCollapsed = false
				st.collapsed.Set(false)
			}
			if o.Disabled {
				hovered = false
				dragging = false
				if st.dragging {
					st.dragging = false
					st.dragState.Set(false)
				}
			}

			sashPx := sashSize
			if ext > 0 && sashPx > ext {
				sashPx = ext
			}
			avail := max(ext-sashPx, 0)
			lo, hi := splitRatioBounds(avail, o)

			effRatio := clampRange(rawRatio, lo, hi)
			if isCollapsed && o.Collapsible {
				effRatio = 0
			}

			var firstPx, secondPx float32
			if ext > 0 {
				firstPx = avail * effRatio
				secondPx = max(avail-firstPx, 0)
			}

			applyRatio := func(next float32) {
				prev := ratioState.Peek()
				ratioState.Set(next)
				if next != prev && o.OnChange != nil {
					o.OnChange(next)
				}
			}

			toggleCollapse := func() bool {
				if !o.Collapsible || o.Disabled {
					return false
				}
				if !st.collapsed.Peek() {
					prev := effRatio
					if prev <= 0 {
						if o.DefaultRatio > 0 {
							prev = o.DefaultRatio
						} else {
							prev = 0.5
						}
					}
					st.savedRatio = prev
					st.collapsed.Set(true)
					applyRatio(0)
					return true
				}
				restore := st.savedRatio
				if restore <= 0 {
					if o.DefaultRatio > 0 {
						restore = o.DefaultRatio
					} else {
						restore = 0.5
					}
				}
				curAvail := max(st.extentVal-sashSize, 0)
				cLo, cHi := splitRatioBounds(curAvail, o)
				restore = clampRange(restore, cLo, cHi)
				st.collapsed.Set(false)
				applyRatio(restore)
				return true
			}

			var inner ui.Handle
			if isVert {
				inner = ui.Col(c)
			} else {
				inner = ui.Row(c)
			}
			inner.Fill().OnLayout(func(bounds, _ geom.RectF) {
				m := float32(bounds.W)
				if isVert {
					m = float32(bounds.H)
				}
				if m != st.extentVal {
					st.extentVal = m
					st.extent.Set(m)
				}
			}).Body(func() {
				first := ui.Box(c)
				if ext > 0 {
					if isVert {
						first = first.Size(ui.Fill, ui.Px(firstPx))
					} else {
						first = first.Size(ui.Px(firstPx), ui.Fill)
					}
				} else {
					firstMain := ui.Px(0)
					if effRatio > 0 {
						firstMain = ui.Flex(effRatio)
					}
					if isVert {
						first = first.Size(ui.Fill, firstMain)
					} else {
						first = first.Size(firstMain, ui.Fill)
					}
				}
				if renderFirst != nil {
					renderFirst(c, first)
				}

				sash := ui.Box(c.KeyStr("sash"))
				if ext > 0 {
					if isVert {
						sash = sash.Size(ui.Fill, ui.Px(sashPx))
					} else {
						sash = sash.Size(ui.Px(sashPx), ui.Fill)
					}
				} else {
					if isVert {
						sash = sash.Size(ui.Fill, ui.Px(sashSize))
					} else {
						sash = sash.Size(ui.Px(sashSize), ui.Fill)
					}
				}
				if !o.Disabled {
					if isVert {
						sash = sash.Cursor(input.CursorResizeNS)
					} else {
						sash = sash.Cursor(input.CursorResizeEW)
					}
				}

				orientState := input.AccessHorizontal
				if isVert {
					orientState = input.AccessVertical
				}
				states := orientState
				if o.Disabled {
					states |= input.AccessDisabled
				} else {
					states |= input.AccessFocusable
				}
				var actions input.AccessActions
				if !o.Disabled {
					actions = input.ActionIncrement | input.ActionDecrement | input.ActionSetValue
					if o.Collapsible {
						actions |= input.ActionExpand | input.ActionCollapse
					}
				}

				sash = sash.
					FocusNode(ui.FocusNode{
						Disabled: o.Disabled,
						OnFocus:  func(bool) { st.focused.Set(true) },
						OnBlur:   func() { st.focused.Set(false) },
					}).
					Access(ui.Access{
						Role:        input.RoleSplitter,
						Label:       o.Label,
						Description: o.Description,
						TestID:      o.TestID,
						States:      states,
						Actions:     actions,
						Min:         float64(lo * 100),
						Max:         float64(hi * 100),
						Now:         float64(effRatio * 100),
						Step:        float64(step * 100),
						OnAction: func(kind input.AccessActionKind, ev input.SurfaceEvent) bool {
							if o.Disabled {
								return false
							}
							curAvail := max(st.extentVal-sashSize, 0)
							cLo, cHi := splitRatioBounds(curAvail, o)
							cur := clampRange(ratioState.Peek(), cLo, cHi)
							if st.collapsed.Peek() && o.Collapsible {
								cur = 0
							}
							switch kind {
							case input.AccessIncrement:
								st.collapsed.Set(false)
								applyRatio(clampRange(cur+step, cLo, cHi))
								return true
							case input.AccessDecrement:
								st.collapsed.Set(false)
								applyRatio(clampRange(cur-step, cLo, cHi))
								return true
							case input.AccessSetValue:
								txt := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(ev.Text), "%"))
								pct, err := strconv.ParseFloat(txt, 64)
								if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
									return false
								}
								st.collapsed.Set(false)
								applyRatio(clampRange(float32(pct/100), cLo, cHi))
								return true
							case input.AccessExpand:
								if o.Collapsible && st.collapsed.Peek() {
									return toggleCollapse()
								}
							case input.AccessCollapse:
								if o.Collapsible && !st.collapsed.Peek() {
									return toggleCollapse()
								}
							}
							return false
						},
					}).
					Input(ui.Input{
						Opaque: true,
						OnPointerHover: func(entered bool, _ *ui.InputEvent) {
							if !o.Disabled {
								st.hovered.Set(entered)
							}
						},
						OnPointerDown: func(ev *ui.InputEvent) {
							if o.Disabled || ev.Button != 0 {
								return
							}
							if ev.Clicks == 2 && o.DefaultRatio > 0 {
								curAvail := max(st.extentVal-sashSize, 0)
								cLo, cHi := splitRatioBounds(curAvail, o)
								next := clampRange(o.DefaultRatio, cLo, cHi)
								st.collapsed.Set(false)
								applyRatio(next)
								ev.StopPropagation()
								return
							}
							ev.SetCapture()
							st.dragging = true
							st.dragState.Set(true)
							if isVert {
								st.startPos = ev.WindowY
							} else {
								st.startPos = ev.WindowX
							}
							st.startRatio = effRatio
							ev.StopPropagation()
						},
						OnPointerMove: func(ev *ui.InputEvent) {
							if !st.dragging || o.Disabled {
								return
							}
							curAvail := max(st.extentVal-sashSize, 0)
							if curAvail <= 0 {
								return
							}
							pos := ev.WindowX
							if isVert {
								pos = ev.WindowY
							}
							cLo, cHi := splitRatioBounds(curAvail, o)
							next := clampRange(st.startRatio+(pos-st.startPos)/curAvail, cLo, cHi)
							if st.collapsed.Peek() {
								st.collapsed.Set(false)
							}
							applyRatio(next)
							ev.StopPropagation()
						},
						OnPointerUp: func(ev *ui.InputEvent) {
							if !st.dragging {
								return
							}
							st.dragging = false
							st.dragState.Set(false)
							ev.ReleaseCapture()
							if o.OnDragEnd != nil {
								curAvail := max(st.extentVal-sashSize, 0)
								cLo, cHi := splitRatioBounds(curAvail, o)
								o.OnDragEnd(clampRange(ratioState.Peek(), cLo, cHi))
							}
							ev.StopPropagation()
						},
						OnPointerCancel: func(ev *ui.InputEvent) {
							if !st.dragging {
								return
							}
							st.dragging = false
							st.dragState.Set(false)
							ev.ReleaseCapture()
							if o.OnDragEnd != nil {
								curAvail := max(st.extentVal-sashSize, 0)
								cLo, cHi := splitRatioBounds(curAvail, o)
								o.OnDragEnd(clampRange(ratioState.Peek(), cLo, cHi))
							}
							ev.StopPropagation()
						},
						OnKeyDown: func(ev *ui.InputEvent) {
							if o.Disabled {
								return
							}
							curAvail := max(st.extentVal-sashSize, 0)
							cLo, cHi := splitRatioBounds(curAvail, o)
							cur := clampRange(ratioState.Peek(), cLo, cHi)
							if st.collapsed.Peek() && o.Collapsible {
								cur = 0
							}
							d := step
							if ev.Mods&input.ModShift != 0 {
								d = largeStep
							}
							decKey, incKey := input.KeyLeft, input.KeyRight
							if isVert {
								decKey, incKey = input.KeyUp, input.KeyDown
							}
							switch ev.Key {
							case decKey:
								st.collapsed.Set(false)
								applyRatio(clampRange(cur-d, cLo, cHi))
								ev.StopPropagation()
							case incKey:
								st.collapsed.Set(false)
								applyRatio(clampRange(cur+d, cLo, cHi))
								ev.StopPropagation()
							case input.KeyHome:
								st.collapsed.Set(false)
								applyRatio(cLo)
								ev.StopPropagation()
							case input.KeyEnd:
								st.collapsed.Set(false)
								applyRatio(cHi)
								ev.StopPropagation()
							case input.KeyEnter:
								if toggleCollapse() {
									ev.StopPropagation()
								}
							}
						},
					})

				if renderSash != nil {
					renderSash(c, sash, SashState{
						Ratio:     effRatio,
						Dragging:  dragging,
						Hovered:   hovered,
						Focused:   focused,
						Collapsed: isCollapsed && o.Collapsible,
						Index:     0,
					})
				}

				second := ui.Box(c)
				if ext > 0 {
					if isVert {
						second = second.Size(ui.Fill, ui.Px(secondPx))
					} else {
						second = second.Size(ui.Px(secondPx), ui.Fill)
					}
				} else {
					rem := max(1-effRatio, 0)
					secondMain := ui.Px(0)
					if rem > 0 {
						secondMain = ui.Flex(rem)
					}
					if isVert {
						second = second.Size(ui.Fill, secondMain)
					} else {
						second = second.Size(secondMain, ui.Fill)
					}
				}
				if renderSecond != nil {
					renderSecond(c, second)
				}
			})
		})
	})

	return root
}

func splitRatioBounds(avail float32, o SplitPaneOpts) (lo, hi float32) {
	lo = clamp01(o.MinRatio)
	hi = o.MaxRatio
	if hi <= 0 {
		hi = 1
	} else {
		hi = clamp01(hi)
	}
	if hi < lo {
		hi = lo
	}
	if avail > 0 {
		if o.MinFirst > 0 {
			lo = max(lo, o.MinFirst/avail)
		}
		if o.MinSecond > 0 {
			hi = min(hi, 1-o.MinSecond/avail)
		}
		lo = clamp01(lo)
		hi = clamp01(hi)
		if hi < lo {
			minF := max(o.MinFirst, 0)
			minS := max(o.MinSecond, 0)
			if sum := minF + minS; sum > 0 {
				lo = clamp01(minF / sum)
			} else {
				lo = clamp01((lo + hi) * 0.5)
			}
			hi = lo
		}
	}
	return lo, hi
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampRange(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
