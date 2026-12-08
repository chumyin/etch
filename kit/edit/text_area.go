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
	MarkedRects    []geom.RectF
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
	Dir              ui.Dir
	Placeholder      string
	Style            text.Style
	TextColor        ui.Color
	PlaceholderColor ui.Color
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
	DescribedBy      []*ui.Ref
	ErrorMessage     []*ui.Ref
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
	ox := float32(0)
	if fc.hasTextBounds {
		ox = max(float32(fc.textBounds.X-fc.rootBounds.X), 0)
	}
	return max(float32(fc.rootBounds.W)-ox*2, 0)
}

func ensureTextAreaCaretVisible(buf *TextBuffer, scroll *ui.ScrollState, vpH float32) {
	if scroll == nil || vpH <= 0 {
		return
	}
	sx, sy := scroll.Offset()
	buf.scrollX = sx
	buf.scrollY = sy
	cr := buf.CaretRect()
	// cr.Y is relative to viewport (layoutY - sy); convert back to layoutY.
	layY := float32(cr.Y) + sy
	layBottom := layY + float32(cr.H)
	nextSY := sy
	if layY < sy {
		nextSY = max(layY, 0)
	} else if layBottom > sy+vpH {
		nextSY = layBottom - vpH
	}
	if nextSY != sy {
		scroll.ScrollTo(sx, nextSY)
		buf.scrollY = nextSY
	}
}

// TextArea creates a pure headless, focusable, IME-aware multi-line text area
// bound bidirectionally to value. The root ui.Box is allocated first so the
// enclosing ui.Key binds directly to the returned ui.Handle, while value.Get(c) is
// isolated inside an inner ui.Scope so steady typing never rebuilds parent scopes.
func TextArea(c *ui.Ctx, value *ui.State[string], opts ...TextAreaOpts) ui.Handle {
	h := ui.Box(c)
	var o TextAreaOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	isRTL := o.Dir == ui.DirRTL || (o.Dir == ui.DirAuto && c != nil && c.Env().RightToLeft)
	if o.Dir != ui.DirAuto {
		h = h.Dir(o.Dir)
	}

	ctrl := ui.Use(c, func() *textFieldCtrl {
		initStr := ""
		if value != nil {
			initStr = value.Peek()
		}
		return newTextFieldCtrl(initStr)
	})
	fieldRef := ui.UseRef(c)
	h = h.Ref(fieldRef)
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

	scaledStyle := o.Style
	textScale := float32(1)
	if c != nil {
		textScale = c.TextScale()
	}
	if textScale != 1 {
		base := scaledStyle.Size
		if base <= 0 {
			base = 14
		}
		scaledStyle.Size = base * textScale
	}
	effSize := scaledStyle.FontSize()
	buf.lineHeight = max(effSize*1.25, 14)
	buf.charAdvance = max(effSize*0.55, 6)

	var ts *text.System
	if c != nil && c.Runtime() != nil {
		ts = c.Runtime().Text
	}
	docParamsFn := func() text.Params {
		w := float32(0)
		if !o.NoWrap {
			w = ctrl.wrapWidth(false)
		}
		return text.Params{
			Style:      scaledStyle,
			Width:      w,
			NoWrap:     o.NoWrap,
			KeepSpaces: true,
			RTL:        isRTL,
		}
	}
	var shaper func(string) *text.Layout
	if ts != nil {
		shaper = func(disp string) *text.Layout {
			p := docParamsFn()
			p.Text = disp
			return ts.Layout(p)
		}
	}
	buf.setShaper(shaper)
	buf.setDocShaper(ts, docParamsFn)
	if !ctrl.shapeInit || ctrl.lastStyle != scaledStyle || ctrl.lastNoWrap != o.NoWrap || ctrl.lastRTL != isRTL {
		if ctrl.shapeInit {
			buf.invalidateLayout()
		}
		ctrl.lastStyle = scaledStyle
		ctrl.lastNoWrap = o.NoWrap
		ctrl.lastRTL = isRTL
		ctrl.shapeInit = true
	}
	buf.SyncFromState(o.Placeholder)

	scrollOffset := func() (float32, float32) {
		if o.Scroll != nil {
			return o.Scroll.Offset()
		}
		return 0, 0
	}
	buf.scrollX, buf.scrollY = scrollOffset()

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

	ctrl.accessOn = c.Env().AccessibilityOn
	accessCfg := textAccessConfig{
		buf:           buf,
		purpose:       input.TextPurposeMultiline,
		disabled:      o.Disabled,
		readOnly:      o.ReadOnly,
		invalid:       o.Invalid,
		multiline:     true,
		accessEnabled: ctrl.accessOn,
		label:        o.Label,
		placeholder:  o.Placeholder,
		description:  o.Description,
		testID:       o.TestID,
		describedBy:  o.DescribedBy,
		errorMessage: o.ErrorMessage,
		syncIME:      syncIME,
	}
	if ctrl.accessOn && ctrl.hasRootBounds {
		accessCfg.lineBoxes = buf.LineBoxes(ctrl.rootBounds.X, ctrl.rootBounds.Y)
	}

	if o.Scroll != nil {
		axes := ui.ScrollVertical
		if o.NoWrap {
			axes = ui.ScrollBoth
		}
		h = h.Clip(ui.ClipRect).Scroll(ui.ScrollOpts{
			State: o.Scroll, Axes: axes,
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
			TextInput(ui.TextInputOpts{
				Client:  buf,
				Purpose: input.TextPurposeMultiline,
			})
	} else {
		h = h.TextInput(ui.TextInputOpts{
			Client:  nil,
			Purpose: input.TextPurposeMultiline,
		})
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
			prevHad := ctrl.hasRootBounds
			prevBounds := ctrl.rootBounds
			ctrl.rootBounds = bounds
			ctrl.hasRootBounds = true
			ctrl.updateOrigin()
			wrapW := ctrl.wrapWidth(o.NoWrap)
			if ts != nil && !o.NoWrap && wrapW > 0 && (wrapW != ctrl.lastWrapW || textScale != ctrl.lastTextScale) {
				ctrl.lastWrapW = wrapW
				ctrl.lastTextScale = textScale
				buf.invalidateLayout()
			}
			if o.Render == nil && ctrl.accessOn && (!prevHad || prevBounds != bounds) {
				cfg := accessCfg
				cfg.accessEnabled = ctrl.accessOn
				cfg.lineBoxes = buf.LineBoxes(bounds.X, bounds.Y)
				h.Access(buildTextAccess(cfg))
			}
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
						ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
						syncIME()
					}
					ev.StopPropagation()
					return
				case input.KeyTab:
					if o.AcceptTab && !o.ReadOnly {
						buf.ReplaceText(nil, "\t")
						ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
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
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyDown:
					if super {
						buf.MoveDocEnd(shift)
					} else {
						buf.MoveDown(shift)
					}
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyPageUp:
					lines := max(1, int(ctrl.viewportHeight()/buf.effectiveLineHeight()))
					buf.MoveLines(-lines, shift)
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyPageDown:
					lines := max(1, int(ctrl.viewportHeight()/buf.effectiveLineHeight()))
					buf.MoveLines(lines, shift)
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
					syncIME()
					ev.StopPropagation()
					return
				}
				if handleCommonEditKeyDown(ev, buf, o.ReadOnly, false, readClip, writeClip, o.OnCancel) {
					ensureTextAreaCaretVisible(buf, o.Scroll, ctrl.viewportHeight())
					syncIME()
				}
			},
		}).
		Access(buildTextAccess(accessCfg)).
		Body(func() {
			envDirty := ctrl.lastBuildScale != textScale || ctrl.lastBuildAccess != ctrl.accessOn
			ui.ScopeWhen(c, envDirty, func(c *ui.Ctx) {
				if value != nil {
					_ = value.Get(c)
				}
				_ = ctrl.rev.Get(c)
				buf.SyncFromState(o.Placeholder)
				buf.scrollX, buf.scrollY = scrollOffset()
				ctrl.accessOn = c.Env().AccessibilityOn
				ctrl.lastBuildScale = textScale
				ctrl.lastBuildAccess = ctrl.accessOn
				cfg := accessCfg
				cfg.accessEnabled = ctrl.accessOn
				if ctrl.accessOn && ctrl.hasRootBounds {
					cfg.lineBoxes = buf.LineBoxes(ctrl.rootBounds.X, ctrl.rootBounds.Y)
				}
				h.Access(buildTextAccess(cfg))

				empty := buf.RuneCount() == 0
				focused := fieldRef.IsFocused()

				if o.Render != nil {
					disp := buf.DisplayText()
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
						CaretRect:      buf.CaretRect(),
						SelectionRects: buf.SelectionRects(),
						MarkedRange:    marked,
						MarkedRects:    buf.MarkedRects(),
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

				var th ui.Handle
				if buf.Multiline && buf.MaskChar == 0 && buf.Len() >= 4096 {
					buf.useSourceView = true
					th = ui.TextSource(c, buf.ensureDocSource(), o.Style)
				} else {
					if buf.useSourceView {
						buf.useSourceView = false
						buf.syncDisplayState()
					}
					th = ui.TextState(c, buf.displayState, o.Style)
				}
				th = th.OnLayout(func(bounds, _ geom.RectF) {
					ctrl.textBounds = bounds
					ctrl.hasTextBounds = true
					ctrl.updateOrigin()
				})
				if o.NoWrap {
					th = th.NoWrap()
				}
				if empty && o.PlaceholderColor != (ui.Color{}) {
					th = th.Fg(o.PlaceholderColor)
				} else if o.TextColor != (ui.Color{}) {
					th = th.Fg(o.TextColor)
				}
			})
		})

	return h
}
