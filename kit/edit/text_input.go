package edit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TextInputRenderState supplies live editing, geometry, and focus state to a
// custom TextInput Render callback.
type TextInputRenderState struct {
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
	ScrollX        float32
	MarkedRange    input.TextRange
	HasMarked      bool
	Disabled       bool
	ReadOnly       bool
	Invalid        bool
	Buffer         *TextBuffer
}

// TextInputOpts configures a pure headless single-line edit.TextInput.
type TextInputOpts struct {
	Buffer           *TextBuffer
	Purpose          input.TextInputPurpose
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
	Password         bool
	MaskChar         rune
	Filter           func(string) string
	Label            string
	Description      string
	TestID           string
	DescribedBy      []ui.NodeKey
	ErrorMessage     []ui.NodeKey
	OnChange         func(string)
	OnSubmit         func(string)
	OnCancel         func()
	OnFocus          func(visible bool)
	OnBlur           func()
	ReadClipboard    func() string
	WriteClipboard   func(string)
	Render           func(c *ui.Ctx, st TextInputRenderState)
}

type dragSelectMode uint8

const (
	dragSelectNone dragSelectMode = iota
	dragSelectChar
	dragSelectWord
	dragSelectLine
)

type textFieldCtrl struct {
	buf                *TextBuffer
	rev                *ui.State[uint64]
	rootBounds         geom.RectF
	hasRootBounds      bool
	textBounds         geom.RectF
	hasTextBounds      bool
	dragActive         bool
	dragMode           dragSelectMode
	dragAnchorOrig     input.TextRange
	lastWrapW          float32
	lastCaretRev       uint64
	pendingCaretScroll bool
	onLayoutChange     func()
}

func newTextFieldCtrl(initial string) *textFieldCtrl {
	buf := NewTextBuffer(initial)
	return &textFieldCtrl{
		buf: buf,
		rev: buf.rev,
	}
}

func (fc *textFieldCtrl) updateOrigin() {
	if fc.hasRootBounds && fc.hasTextBounds {
		ox := float32(fc.textBounds.X - fc.rootBounds.X)
		oy := float32(fc.textBounds.Y - fc.rootBounds.Y)
		fc.buf.SetOrigin(ox, oy)
	}
}

func (fc *textFieldCtrl) viewportWidth(noWrap bool) float32 {
	if !fc.hasRootBounds {
		return 0
	}
	if !noWrap && fc.hasTextBounds && fc.textBounds.W > 0 {
		return float32(fc.textBounds.W)
	}
	ox := float32(0)
	if fc.hasTextBounds {
		ox = max(float32(fc.textBounds.X-fc.rootBounds.X), 0)
	}
	return max(float32(fc.rootBounds.W)-ox*2, 0)
}

func (fc *textFieldCtrl) viewportHeight() float32 {
	if !fc.hasRootBounds {
		return 0
	}
	oy := float32(0)
	if fc.hasTextBounds {
		oy = max(float32(fc.textBounds.Y-fc.rootBounds.Y), 0)
	}
	return max(float32(fc.rootBounds.H)-oy*2, 0)
}

func (fc *textFieldCtrl) ensureSingleLineCaretVisible() {
	vpW := fc.viewportWidth(false)
	if vpW <= 0 {
		fc.buf.scrollX = 0
		return
	}
	lay := fc.buf.usableLayout()
	if lay == nil || lay.Width <= vpW {
		fc.buf.scrollX = 0
		return
	}
	rCaret := fc.buf.UTF16ToRune(fc.buf.caret)
	cx, _, _ := lay.CaretAt(text.CaretPosition{Index: rCaret, Affinity: fc.buf.affinity})
	sx := fc.buf.scrollX
	if cx < sx {
		sx = max(cx-8, 0)
	} else if cx+2 > sx+vpW {
		sx = cx + 2 - vpW
	}
	maxSX := max(lay.Width-vpW+2, 0)
	fc.buf.scrollX = min(max(sx, 0), maxSX)
}

func (fc *textFieldCtrl) handlePointerDown(ev *ui.InputEvent, disabled, multiline bool, syncIME func()) {
	if disabled || ev.Button != 0 {
		return
	}
	lx := ev.LocalX - fc.buf.originX
	ly := ev.LocalY - fc.buf.originY
	switch {
	case ev.Clicks >= 3:
		idx := fc.buf.IndexForLocalPoint(lx, ly)
		if multiline {
			fc.buf.SelectLineAt(idx)
			fc.dragMode = dragSelectLine
		} else {
			fc.buf.SelectAll()
			fc.dragMode = dragSelectLine
		}
		fc.dragAnchorOrig = fc.buf.Selection().Range
		fc.dragActive = true
		ev.SetCapture()
	case ev.Clicks == 2:
		idx := fc.buf.IndexForLocalPoint(lx, ly)
		fc.buf.SelectWordAt(idx)
		fc.dragMode = dragSelectWord
		fc.dragAnchorOrig = fc.buf.Selection().Range
		fc.dragActive = true
		ev.SetCapture()
	default:
		idx, aff := fc.buf.positionForLocalPoint(lx, ly)
		if ev.Mods&input.ModShift != 0 {
			fc.buf.extendSelectionTo(idx, aff)
		} else {
			fc.buf.SetSelectionWithAffinity(idx, idx, aff)
		}
		fc.dragMode = dragSelectChar
		fc.dragActive = true
		ev.SetCapture()
	}
	if !multiline {
		fc.ensureSingleLineCaretVisible()
	}
	syncIME()
}

func (fc *textFieldCtrl) handlePointerMove(ev *ui.InputEvent, disabled, multiline bool, syncIME func()) {
	if disabled || !fc.dragActive {
		return
	}
	lx := ev.LocalX - fc.buf.originX
	ly := ev.LocalY - fc.buf.originY
	idx, aff := fc.buf.positionForLocalPoint(lx, ly)
	switch fc.dragMode {
	case dragSelectChar:
		fc.buf.extendSelectionTo(idx, aff)
	case dragSelectWord:
		fc.buf.SelectWordAt(idx)
		cur := fc.buf.Selection().Range
		if cur.End <= fc.dragAnchorOrig.Start {
			fc.buf.SetSelection(fc.dragAnchorOrig.End, cur.Start)
		} else if cur.Start >= fc.dragAnchorOrig.End {
			fc.buf.SetSelection(fc.dragAnchorOrig.Start, cur.End)
		} else {
			fc.buf.SetSelection(min(fc.dragAnchorOrig.Start, cur.Start), max(fc.dragAnchorOrig.End, cur.End))
		}
	case dragSelectLine:
		if multiline {
			fc.buf.SelectLineAt(idx)
			cur := fc.buf.Selection().Range
			if cur.End <= fc.dragAnchorOrig.Start {
				fc.buf.SetSelection(fc.dragAnchorOrig.End, cur.Start)
			} else if cur.Start >= fc.dragAnchorOrig.End {
				fc.buf.SetSelection(fc.dragAnchorOrig.Start, cur.End)
			} else {
				fc.buf.SetSelection(min(fc.dragAnchorOrig.Start, cur.Start), max(fc.dragAnchorOrig.End, cur.End))
			}
		}
	}
	if !multiline {
		fc.ensureSingleLineCaretVisible()
	}
	syncIME()
}

func (fc *textFieldCtrl) handlePointerUpOrCancel(ev *ui.InputEvent) {
	if fc.dragActive {
		fc.dragActive = false
		fc.dragMode = dragSelectNone
		ev.ReleaseCapture()
	}
}

func handleCommonEditKeyDown(
	ev *ui.InputEvent,
	buf *TextBuffer,
	readOnly bool,
	masked bool,
	readClip func() string,
	writeClip func(string),
	onCancel func(),
) bool {
	cmd := ev.Mods&(input.ModSuper|input.ModCtrl) != 0
	super := ev.Mods&input.ModSuper != 0
	wordMod := ev.Mods&(input.ModAlt|input.ModCtrl) != 0 && !super
	shift := ev.Mods&input.ModShift != 0

	switch ev.Key {
	case input.KeyBackspace:
		if !readOnly {
			if wordMod {
				buf.DeleteWordBackward()
			} else if super {
				if buf.HasSelection() {
					buf.Backspace()
				} else {
					cur := buf.Selection().Range.End
					buf.MoveHome(true)
					if buf.HasSelection() {
						buf.Backspace()
					} else {
						buf.SetSelection(cur, cur)
					}
				}
			} else {
				buf.Backspace()
			}
		}
		ev.StopPropagation()
		return true
	case input.KeyDelete:
		if !readOnly {
			if wordMod {
				buf.DeleteWordForward()
			} else {
				buf.DeleteForward()
			}
		}
		ev.StopPropagation()
		return true
	case input.KeyLeft:
		if super {
			buf.MoveHome(shift)
		} else if wordMod {
			buf.MoveWordLeft(shift)
		} else {
			buf.MoveLeft(shift)
		}
		ev.StopPropagation()
		return true
	case input.KeyRight:
		if super {
			buf.MoveEnd(shift)
		} else if wordMod {
			buf.MoveWordRight(shift)
		} else {
			buf.MoveRight(shift)
		}
		ev.StopPropagation()
		return true
	case input.KeyHome:
		if cmd {
			buf.MoveDocStart(shift)
		} else {
			buf.MoveHome(shift)
		}
		ev.StopPropagation()
		return true
	case input.KeyEnd:
		if cmd {
			buf.MoveDocEnd(shift)
		} else {
			buf.MoveEnd(shift)
		}
		ev.StopPropagation()
		return true
	case input.KeyEscape:
		if onCancel != nil {
			onCancel()
			ev.StopPropagation()
			return true
		}
	case input.KeyA:
		if cmd {
			buf.SelectAll()
			ev.StopPropagation()
			return true
		}
	case input.KeyC:
		if cmd {
			if !masked {
				if sel := buf.SelectedText(); sel != "" {
					writeClip(sel)
				}
			}
			ev.StopPropagation()
			return true
		}
	case input.KeyX:
		if cmd && !readOnly {
			if !masked {
				if sel := buf.SelectedText(); sel != "" {
					writeClip(sel)
					buf.ReplaceText(nil, "")
				}
			}
			ev.StopPropagation()
			return true
		}
	case input.KeyV:
		if cmd && !readOnly {
			if clip := readClip(); clip != "" {
				buf.ReplaceText(nil, clip)
			}
			ev.StopPropagation()
			return true
		}
	case input.KeyZ:
		if cmd && !readOnly {
			if shift {
				buf.Redo()
			} else {
				buf.Undo()
			}
			ev.StopPropagation()
			return true
		}
	case input.KeyY:
		if (ev.Mods&input.ModCtrl != 0) && !readOnly {
			buf.Redo()
			ev.StopPropagation()
			return true
		}
	}
	return false
}

type textAccessConfig struct {
	buf          *TextBuffer
	purpose      input.TextInputPurpose
	disabled     bool
	readOnly     bool
	invalid      bool
	multiline    bool
	label        string
	placeholder  string
	description  string
	testID       string
	describedBy  []ui.NodeKey
	errorMessage []ui.NodeKey
	syncIME      func()
}

func buildTextAccess(cfg textAccessConfig) ui.Access {
	var states input.AccessStates
	if !cfg.disabled {
		states |= input.AccessFocusable
	} else {
		states |= input.AccessDisabled
	}
	if cfg.readOnly {
		states |= input.AccessReadOnly
	}
	if cfg.invalid {
		states |= input.AccessInvalid
	}
	if cfg.multiline {
		states |= input.AccessMultiline
	}
	if cfg.purpose == input.TextPurposeSearch {
		states |= input.AccessSearch
	}
	if cfg.purpose == input.TextPurposePassword || cfg.buf.MaskChar != 0 {
		states |= input.AccessPassword
	}
	var actions input.AccessActions
	if !cfg.disabled && !cfg.readOnly {
		actions |= input.ActionSetValue
	}
	val := cfg.buf.Text()
	if states&input.AccessPassword != 0 {
		val = cfg.buf.DisplayText()
	}
	rs := cfg.buf.RuneSelection()
	return ui.Access{
		Role:         input.RoleTextField,
		Label:        cfg.label,
		Value:        val,
		Placeholder:  cfg.placeholder,
		Description:  cfg.description,
		TestID:       cfg.testID,
		States:       states,
		Actions:      actions,
		SelStart:     rs[0],
		SelEnd:       rs[1],
		DescribedBy:  cfg.describedBy,
		ErrorMessage: cfg.errorMessage,
		OnAction: func(kind input.AccessActionKind, ev input.SurfaceEvent) bool {
			if cfg.disabled {
				return false
			}
			switch kind {
			case input.AccessSetValue:
				if cfg.readOnly {
					return false
				}
				cfg.buf.SetText(ev.Text)
				if cfg.syncIME != nil {
					cfg.syncIME()
				}
				return true
			case input.AccessInsertText:
				if cfg.readOnly {
					return false
				}
				cfg.buf.ReplaceText(nil, ev.Text)
				if cfg.syncIME != nil {
					cfg.syncIME()
				}
				return true
			case input.AccessSelectText:
				cfg.buf.SetSelectionRunes(ev.From, ev.To)
				if cfg.syncIME != nil {
					cfg.syncIME()
				}
				return true
			}
			return false
		},
	}
}

// TextInput creates a pure headless, focusable, IME-aware single-line text input
// bound bidirectionally to value. The root ui.Row is allocated first so caller
// c.KeyStr(...) binds directly to the returned ui.Handle, while value.Get(c) is
// isolated inside an inner ui.Scope so steady typing never rebuilds parent scopes.
func TextInput(c *ui.Ctx, value *ui.State[string], opts ...TextInputOpts) ui.Handle {
	h := ui.Row(c).Align(ui.AlignStart, ui.AlignCenter)
	var o TextInputOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	purpose := o.Purpose
	maskChar := o.MaskChar
	if o.Password {
		if purpose == 0 {
			purpose = input.TextPurposePassword
		}
		if maskChar == 0 {
			maskChar = '•'
		}
	} else if purpose == input.TextPurposePassword && maskChar == 0 {
		maskChar = '•'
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
	buf.Multiline = false
	buf.ReadOnly = o.ReadOnly
	buf.MaxLength = o.MaxLength
	buf.MaskChar = maskChar
	buf.Filter = o.Filter
	buf.OnChange = o.OnChange
	buf.BindState(value)

	if o.Style.Size > 0 {
		buf.lineHeight = max(o.Style.Size*1.25, 14)
		buf.charAdvance = max(o.Style.Size*0.55, 6)
	}

	var shaper func(string) *text.Layout
	if c != nil && c.Runtime() != nil && c.Runtime().Text != nil {
		ts := c.Runtime().Text
		style := o.Style
		shaper = func(disp string) *text.Layout {
			return ts.Layout(text.Params{
				Text:       disp,
				Style:      style,
				NoWrap:     true,
				KeepSpaces: true,
			})
		}
	}
	buf.setShaper(shaper)
	buf.SyncFromState(o.Placeholder)
	if shaper != nil {
		buf.SetLayout(shaper(buf.DisplayText()), buf.scrollX, 0, buf.lineHeight)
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
		purpose:      purpose,
		disabled:     o.Disabled,
		readOnly:     o.ReadOnly,
		invalid:      o.Invalid,
		multiline:    false,
		label:        o.Label,
		placeholder:  o.Placeholder,
		description:  o.Description,
		testID:       o.TestID,
		describedBy:  o.DescribedBy,
		errorMessage: o.ErrorMessage,
		syncIME:      syncIME,
	}

	if !o.Disabled {
		h = h.
			Focusable().
			Cursor(input.CursorText).
			TextInputOpts(ui.TextInputOpts{
				Client:  buf,
				Purpose: purpose,
			})
	} else {
		h = h.TextInputOpts(ui.TextInputOpts{
			Client:  nil,
			Purpose: purpose,
		})
	}

	masked := maskChar != 0 || purpose == input.TextPurposePassword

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
			ctrl.ensureSingleLineCaretVisible()
		}).
		Input(ui.Input{
			Opaque: true,
			OnPointerDown: func(ev *ui.InputEvent) {
				ctrl.handlePointerDown(ev, o.Disabled, false, syncIME)
			},
			OnPointerMove: func(ev *ui.InputEvent) {
				ctrl.handlePointerMove(ev, o.Disabled, false, syncIME)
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
				switch ev.Key {
				case input.KeyEnter:
					if o.OnSubmit != nil {
						o.OnSubmit(buf.Text())
					}
					ev.StopPropagation()
					return
				case input.KeyUp:
					if ev.Mods&input.ModSuper != 0 {
						buf.MoveDocStart(ev.Mods&input.ModShift != 0)
					} else {
						buf.MoveHome(ev.Mods&input.ModShift != 0)
					}
					ctrl.ensureSingleLineCaretVisible()
					syncIME()
					ev.StopPropagation()
					return
				case input.KeyDown:
					if ev.Mods&input.ModSuper != 0 {
						buf.MoveDocEnd(ev.Mods&input.ModShift != 0)
					} else {
						buf.MoveEnd(ev.Mods&input.ModShift != 0)
					}
					ctrl.ensureSingleLineCaretVisible()
					syncIME()
					ev.StopPropagation()
					return
				}
				if handleCommonEditKeyDown(ev, buf, o.ReadOnly, masked, readClip, writeClip, o.OnCancel) {
					ctrl.ensureSingleLineCaretVisible()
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
				_ = ctrl.rev.Get(c)
				buf.SyncFromState(o.Placeholder)
				if shaper != nil {
					buf.SetLayout(shaper(buf.DisplayText()), buf.scrollX, 0, buf.lineHeight)
				}
				ctrl.ensureSingleLineCaretVisible()
				h.Access(buildTextAccess(accessCfg))

				disp := buf.DisplayText()
				empty := buf.RuneCount() == 0
				focused := fieldKey != 0 && c.IsFocused(fieldKey)

				ui.Box(c.KeyStr("_content")).Size(ui.Fill, ui.Hug).Clip(ui.ClipRect).
					OnLayout(func(bounds, _ geom.RectF) {
						ctrl.textBounds = bounds
						ctrl.hasTextBounds = true
						ctrl.updateOrigin()
					}).
					Body(func() {
						if o.Render != nil {
							marked, hasMarked := buf.MarkedRange()
							o.Render(c, TextInputRenderState{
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
								ScrollX:        buf.scrollX,
								MarkedRange:    marked,
								HasMarked:      hasMarked,
								Disabled:       o.Disabled,
								ReadOnly:       o.ReadOnly,
								Invalid:        o.Invalid,
								Buffer:         buf,
							})
							return
						}

						showCaret := focused && !o.Disabled
						if showCaret && buf.HasSelection() {
							selCol := resolveSelectionColor(o.SelectionColor)
							lh := buf.effectiveLineHeight()
							for i, sr := range buf.SelectionRects() {
								sh := float32(sr.H)
								if sh <= 0 {
									sh = lh
								}
								ui.Box(c.KeyInt(i)).Float().
									Pos(float32(sr.X), float32(sr.Y)).
									Size(ui.Px(float32(sr.W)), ui.Px(sh)).
									Bg(selCol).Radius(2)
							}
						}
						th := ui.TextState(c, buf.displayState, o.Style).NoWrap(true)
						if buf.scrollX != 0 {
							th = th.TranslateX(ui.F(-buf.scrollX))
						}
						if empty && o.PlaceholderColor != nil {
							th = th.Fg(*o.PlaceholderColor)
						} else if o.TextColor != nil {
							th = th.Fg(*o.TextColor)
						}
						if showCaret {
							cr := buf.CaretRect()
							cx := float32(cr.X)
							if empty || cx < 0 {
								cx = 0
							}
							ch := float32(cr.H)
							if ch < 12 {
								ch = buf.effectiveLineHeight()
							}
							ui.Box(c.KeyStr("_caret")).Float().
								Pos(cx, 1).
								Size(ui.Px(1.5), ui.Px(max(ch-2, 12))).
								Bg(resolveCaretColor(o.CaretColor, o.TextColor)).
								Radius(0.75)
						}
					})
			})
		})

	return h
}

func resolveCaretColor(caretColor, textColor *ui.Color) ui.Color {
	if caretColor != nil {
		return *caretColor
	}
	if textColor != nil {
		return *textColor
	}
	return ui.Hex(0x0F172A)
}

func resolveSelectionColor(selColor *ui.Color) ui.Color {
	if selColor != nil {
		return *selColor
	}
	return ui.RGBA(37.0/255.0, 99.0/255.0, 235.0/255.0, 0.22)
}

func safeReadClipboardText() (out string) {
	defer func() { _ = recover() }()
	return clipboard.Clipboard.ReadText()
}

func safeWriteClipboardText(txt string) {
	defer func() { _ = recover() }()
	clipboard.Clipboard.WriteText(txt)
}
