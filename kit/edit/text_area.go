package edit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TextAreaRenderState supplies live multiline editing, layout geometry, line
// boxes, and focus state to a custom TextArea Render callback.
type TextAreaRenderState struct {
	Handle         ui.Handle
	Text           string
	DisplayText    string
	Placeholder    string
	Empty          bool
	Focused        bool
	Selection      input.TextRange
	RuneSelection  [2]int
	CaretRect      geom.RectF
	SelectionRects []geom.RectF
	MarkedRange    input.TextRange
	HasMarked      bool
	Disabled       bool
	ReadOnly       bool
	Invalid        bool
	LineCount      int
	LineBoxes      []input.AccessLineBox
	Buffer         *TextBuffer
}

// TextAreaOpts configures a pure headless, multiline, IME-aware edit.TextArea.
type TextAreaOpts struct {
	Buffer           *TextBuffer
	Placeholder      string
	Style            text.Style
	TextColor        *ui.Color
	PlaceholderColor *ui.Color
	CaretColor       *ui.Color
	SelectionColor   *ui.Color
	Disabled         bool
	ReadOnly         bool
	Invalid          bool
	MaxLength        int
	AcceptTab        bool
	NoWrap           bool
	Scroll           *ui.ScrollState
	Filter           func(string) string
	Label            string
	Description      string
	TestID           string
	DescribedBy      []ui.NodeKey
	ErrorMessage     []ui.NodeKey
	OnChange         func(string)
	OnSubmit         func(string) // invoked on Cmd/Ctrl+Enter
	OnCancel         func()
	OnFocus          func(visible bool)
	OnBlur           func()
	ReadClipboard    func() string
	WriteClipboard   func(string)
	Render           func(c *ui.Ctx, st TextAreaRenderState)
}

func (fc *textFieldCtrl) wrapWidth(noWrap bool) float32 {
	if noWrap || !fc.hasRootBounds {
		return 0
	}
	if fc.hasTextBounds && fc.textBounds.W > 0 {
		return float32(fc.textBounds.W)
	}
	ox := float32(0)
	if fc.hasTextBounds {
		ox = max(float32(fc.textBounds.X-fc.rootBounds.X), 0)
	}
	return max(float32(fc.rootBounds.W)-ox*2, 0)
}

func ensureTextAreaCaretVisible(buf *TextBuffer, scroll *ui.ScrollState, vpW, vpH float32, horiz bool) bool {
	if scroll == nil || (vpH <= 0 && (!horiz || vpW <= 0)) {
		return false
	}
	sx, sy := scroll.Offset()
	buf.scrollX = sx
	buf.scrollY = sy
	cr := buf.CaretRect()
	nextSX, nextSY := sx, sy
	if vpH > 0 {
		// cr.Y is relative to viewport (layoutY - sy); convert back to layoutY.
		layY := float32(cr.Y) + sy
		layBottom := layY + float32(cr.H)
		if layY < sy {
			nextSY = max(layY, 0)
		} else if layBottom > sy+vpH {
			nextSY = layBottom - vpH
		}
	}
	if horiz && vpW > 0 {
		layX := float32(cr.X) + sx
		if layX < sx {
			nextSX = max(layX-8, 0)
		} else if layX+2 > sx+vpW {
			nextSX = layX + 2 - vpW
		}
		if nextSX < 0 {
			nextSX = 0
		}
	}
	if nextSX != sx || nextSY != sy {
		scroll.ScrollTo(nextSX, nextSY)
		gotX, gotY := scroll.Offset()
		buf.scrollX = gotX
		buf.scrollY = gotY
		return (horiz && gotX != nextSX) || gotY != nextSY
	}
	return false
}

// TextArea creates a pure headless, focusable, IME-aware multi-line text area
// bound bidirectionally to value. The root ui.Box is allocated first so caller
// c.KeyStr(...) binds directly to the returned ui.Handle, while value.Get(c) is
// isolated inside an inner ui.Scope so steady typing never rebuilds parent scopes.
func TextArea(c *ui.Ctx, value *ui.State[string], opts ...TextAreaOpts) ui.Handle {
	h := ui.Box(c)
	var o TextAreaOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	ctrl := ui.Use(c.KeyU64(uint64(h.Key())), func() *textFieldCtrl {
		initStr := ""
		if value != nil {
			initStr = value.Peek()
		}
		return newTextFieldCtrl(initStr)
	})
	if o.Buffer != nil {
		o.Buffer.ensureState()
		ctrl.buf = o.Buffer
		ctrl.rev = o.Buffer.rev
	}
	buf := ctrl.buf
	buf.Multiline = true
	buf.ReadOnly = o.ReadOnly
	buf.MaxLength = o.MaxLength
	buf.MaskChar = 0
	buf.Filter = o.Filter
	buf.OnChange = o.OnChange
	buf.BindState(value)

	if o.Style.Size > 0 {
		buf.lineHeight = max(o.Style.Size*1.25, 14)
		buf.charAdvance = max(o.Style.Size*0.55, 6)
	}

	var ts *text.System
	if c != nil && c.Runtime() != nil {
		ts = c.Runtime().Text
	}
	shapeForWidth := func(disp string, wrapW float32) *text.Layout {
		if ts == nil {
			return nil
		}
		w := wrapW
		if o.NoWrap {
			w = 0
		}
		return ts.Layout(text.Params{
			Text:       disp,
			Style:      o.Style,
			Width:      w,
			NoWrap:     o.NoWrap,
			KeepSpaces: true,
		})
	}
	var shaper func(string) *text.Layout
	if ts != nil {
		shaper = func(disp string) *text.Layout {
			return shapeForWidth(disp, ctrl.wrapWidth(o.NoWrap))
		}
	}
	buf.setShaper(shaper)
	buf.SyncFromState(o.Placeholder)

	scrollOffset := func() (float32, float32) {
		if o.Scroll != nil {
			return o.Scroll.Offset()
		}
		return 0, 0
	}
	if shaper != nil {
		sx, sy := scrollOffset()
		buf.SetLayout(shaper(buf.DisplayText()), sx, sy, buf.lineHeight)
	}

	readClip := o.ReadClipboard
	writeClip := o.WriteClipboard
	if readClip == nil {
		readClip = safeReadClipboardText
	}
	if writeClip == nil {
		writeClip = safeWriteClipboardText
	}

	syncIME := func() {
		c.SyncTextInput()
	}

	accessCfg := textAccessConfig{
		buf:          buf,
		purpose:      input.TextPurposeMultiline,
		disabled:     o.Disabled,
		readOnly:     o.ReadOnly,
		invalid:      o.Invalid,
		multiline:    true,
		label:        o.Label,
		placeholder:  o.Placeholder,
		description:  o.Description,
		testID:       o.TestID,
		describedBy:  o.DescribedBy,
		errorMessage: o.ErrorMessage,
		syncIME:      syncIME,
	}

	if o.Scroll != nil {
		axes := ui.ScrollVertical
		if o.NoWrap {
			axes = ui.ScrollBoth
		}
		h = h.Clip(ui.ClipRect).ScrollState(o.Scroll, ui.ScrollOpts{
			Axes: axes,
			OnOffset: func(x, y float32) {
				buf.scrollX = x
				buf.scrollY = y
				syncIME()
			},
		})
	}

	if !o.Disabled {
		h = h.
			Focusable().
			Cursor(input.CursorText).
			TextInputOpts(ui.TextInputOpts{
				Client:  buf,
				Purpose: input.TextPurposeMultiline,
			})
	} else {
		h = h.TextInputOpts(ui.TextInputOpts{
			Client:  nil,
			Purpose: input.TextPurposeMultiline,
		})
	}

	updateWrapLayout := func() {
		wrapW := ctrl.wrapWidth(o.NoWrap)
		if ts != nil && !o.NoWrap && wrapW > 0 && wrapW != ctrl.lastWrapW {
			ctrl.lastWrapW = wrapW
			sx, sy := scrollOffset()
			buf.SetLayout(shapeForWidth(buf.DisplayText(), wrapW), sx, sy, buf.lineHeight)
		}
	}

	h = h.
		Disabled(o.Disabled).
		OnFocus(func(visible bool) {
			ctrl.rev.Set(ctrl.rev.Peek() + 1)
			if o.OnFocus != nil {
				o.OnFocus(visible)
			}
		}).
		OnBlur(func() {
			ctrl.rev.Set(ctrl.rev.Peek() + 1)
			if o.OnBlur != nil {
				o.OnBlur()
			}
		}).
		OnLayout(func(bounds, _ geom.RectF) {
			ctrl.rootBounds = bounds
			ctrl.hasRootBounds = true
			ctrl.updateOrigin()
			updateWrapLayout()
		}).
		Input(ui.Input{
			Opaque: true,
			OnPointerDown: func(ev *ui.InputEvent) {
				if o.Scroll != nil {
					buf.scrollX, buf.scrollY = o.Scroll.Offset()
				}
				ctrl.handlePointerDown(ev, o.Disabled, true, syncIME)
			},
			OnPointerMove: func(ev *ui.InputEvent) {
				if o.Scroll != nil {
					buf.scrollX, buf.scrollY = o.Scroll.Offset()
				}
				ctrl.handlePointerMove(ev, o.Disabled, true, syncIME)
			},
			OnPointerUp: func(ev *ui.InputEvent) {
				ctrl.handlePointerUpOrCancel(ev)
			},
			OnPointerCancel: func(ev *ui.InputEvent) {
				ctrl.handlePointerUpOrCancel(ev)
			},
			OnKeyDown: func(ev *ui.InputEvent) {
				if o.Disabled {
					return
				}
				shift := ev.Mods&input.ModShift != 0
				cmd := ev.Mods&(input.ModSuper|input.ModCtrl) != 0
				super := ev.Mods&input.ModSuper != 0

				switch ev.Key {
				case input.KeyEnter:
					if cmd {
						if o.OnSubmit != nil {
							o.OnSubmit(buf.Text())
						}
						ev.StopPropagation()
						return
					}
					if !o.ReadOnly {
						buf.ReplaceText(nil, "\n")
						ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
						syncIME()
					}
					ev.StopPropagation()
					return
				case input.KeyTab:
					if o.AcceptTab && !o.ReadOnly {
						buf.ReplaceText(nil, "\t")
						ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
						syncIME()
						ev.StopPropagation()
						return
					}
					return
				case input.KeyUp:
					if super {
						buf.MoveDocStart(shift)
					} else {
						buf.MoveUp(shift)
					}
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyDown:
					if super {
						buf.MoveDocEnd(shift)
					} else {
						buf.MoveDown(shift)
					}
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyPageUp:
					lines := max(1, int(ctrl.viewportHeight()/buf.effectiveLineHeight()))
					buf.MoveLines(-lines, shift)
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyPageDown:
					lines := max(1, int(ctrl.viewportHeight()/buf.effectiveLineHeight()))
					buf.MoveLines(lines, shift)
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					syncIME()
					ev.StopPropagation()
					return
				}
				if handleCommonEditKeyDown(ev, buf, o.ReadOnly, false, readClip, writeClip, o.OnCancel) {
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					syncIME()
				}
			},
		}).
		Access(buildTextAccess(accessCfg)).
		Body(func() {
			fieldKey := h.Key()
			ui.Scope(c, func(c *ui.Ctx) {
				if value != nil {
					_ = value.Get(c)
				}
				curRev := ctrl.rev.Get(c)
				buf.SyncFromState(o.Placeholder)
				if shaper != nil {
					sx, sy := scrollOffset()
					buf.SetLayout(shaper(buf.DisplayText()), sx, sy, buf.lineHeight)
				}
				h.Access(buildTextAccess(accessCfg))

				disp := buf.DisplayText()
				empty := buf.RuneCount() == 0
				focused := fieldKey != 0 && c.IsFocused(fieldKey)
				if curRev != ctrl.lastCaretRev {
					ctrl.lastCaretRev = curRev
					if focused {
						ctrl.pendingCaretScroll = ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
					} else {
						ctrl.pendingCaretScroll = false
					}
				}

				sx, sy := scrollOffset()
				if o.Scroll != nil {
					buf.scrollX = sx
					buf.scrollY = sy
				}

				contentW := ui.Fill
				if o.NoWrap {
					contentW = ui.Hug
				}
				ui.Box(c.KeyStr("_content")).Size(contentW, ui.Hug).
					OnLayout(func(bounds, _ geom.RectF) {
						// nodeBoundsAndVisible subtracts TextArea's own scroll offset from
						// child bounds; add it back so textBounds stays in the same
						// unscrolled frame as rootBounds.
						csx, csy := scrollOffset()
						bounds.X += float64(csx)
						bounds.Y += float64(csy)
						ctrl.textBounds = bounds
						ctrl.hasTextBounds = true
						ctrl.updateOrigin()
						updateWrapLayout()
						if ctrl.pendingCaretScroll {
							ctrl.pendingCaretScroll = false
							ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportWidth(o.NoWrap), ctrl.viewportHeight(), o.NoWrap)
						}
					}).
					Body(func() {
						if o.Render != nil {
							contentCaret := buf.CaretRect()
							contentSel := buf.SelectionRects()
							if o.Scroll != nil {
								contentCaret.X += float64(sx)
								contentCaret.Y += float64(sy)
								for i := range contentSel {
									contentSel[i].X += float64(sx)
									contentSel[i].Y += float64(sy)
								}
							}
							marked, hasMarked := buf.MarkedRange()
							ox, oy := ctrl.rootBounds.X, ctrl.rootBounds.Y
							o.Render(c, TextAreaRenderState{
								Handle:         h,
								Text:           buf.Text(),
								DisplayText:    disp,
								Placeholder:    o.Placeholder,
								Empty:          empty,
								Focused:        focused,
								Selection:      buf.Selection().Range,
								RuneSelection:  buf.RuneSelection(),
								CaretRect:      contentCaret,
								SelectionRects: contentSel,
								MarkedRange:    marked,
								HasMarked:      hasMarked,
								Disabled:       o.Disabled,
								ReadOnly:       o.ReadOnly,
								Invalid:        o.Invalid,
								LineCount:      buf.LineCount(),
								LineBoxes:      buf.LineBoxes(ox, oy),
								Buffer:         buf,
							})
							return
						}

						showCaret := focused && !o.Disabled
						if showCaret && buf.HasSelection() {
							selCol := resolveSelectionColor(o.SelectionColor)
							for i, sr := range buf.SelectionRects() {
								rx, ry := float32(sr.X), float32(sr.Y)
								if o.Scroll != nil {
									rx += sx
									ry += sy
								}
								ui.Box(c.KeyInt(i)).Float().
									Pos(rx, ry).
									Size(ui.Px(float32(sr.W)), ui.Px(float32(sr.H))).
									Bg(selCol).Radius(2)
							}
						}
						th := ui.TextState(c, buf.displayState, o.Style).NoWrap(o.NoWrap)
						if empty && o.PlaceholderColor != nil {
							th = th.Fg(*o.PlaceholderColor)
						} else if o.TextColor != nil {
							th = th.Fg(*o.TextColor)
						}
						if showCaret {
							cr := buf.CaretRect()
							cx, cy := float32(cr.X), float32(cr.Y)
							if o.Scroll != nil {
								cx += sx
								cy += sy
							}
							if empty {
								cx, cy = 0, 0
							}
							ch := float32(cr.H)
							if ch < 12 {
								ch = buf.effectiveLineHeight()
							}
							ui.Box(c.KeyStr("_caret")).Float().
								Pos(max(0, cx), max(0, cy+1)).
								Size(ui.Px(1.5), ui.Px(max(ch-2, 12))).
								Bg(resolveCaretColor(o.CaretColor, o.TextColor)).
								Radius(0.75)
						}
					})
			})
		})

	return h
}
