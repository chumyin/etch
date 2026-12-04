package kit

import (
	"slices"
	"unicode/utf16"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/clipboard"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// TextEditState is a headless single-line UTF-16 text editing controller that
// implements input.TextInputClient cleanly for kit.TextInput.
type TextEditState struct {
	units       []uint16
	sel         input.TextRange
	marked      input.TextRange
	hasMarked   bool
	bound       *ui.State[string]
	display     *ui.State[string]
	placeholder string
	lastSynced  string
	readOnly    bool
	lineHeight  float32
	charAdvance float32
	onChange    func(string)
}

// NewTextEditState constructs a detached TextEditState initialized with text
// and caret positioned at the end.
func NewTextEditState(initial string) *TextEditState {
	u := utf16.Encode([]rune(initial))
	n := len(u)
	shown := initial
	return &TextEditState{
		units:       u,
		sel:         input.TextRange{Start: n, End: n},
		display:     ui.NewState(shown),
		lastSynced:  initial,
		lineHeight:  18,
		charAdvance: 8,
	}
}

func (s *TextEditState) clamp(i int) int {
	return max(0, min(i, len(s.units)))
}

func utf16PrevBoundary(u []uint16, i int) int {
	if i <= 0 {
		return 0
	}
	i--
	if i > 0 && u[i] >= 0xDC00 && u[i] <= 0xDFFF && u[i-1] >= 0xD800 && u[i-1] <= 0xDBFF {
		return i - 1
	}
	return i
}

func utf16NextBoundary(u []uint16, i int) int {
	if i >= len(u) {
		return len(u)
	}
	if i+1 < len(u) && u[i] >= 0xD800 && u[i] <= 0xDBFF && u[i+1] >= 0xDC00 && u[i+1] <= 0xDFFF {
		return i + 2
	}
	return i + 1
}

// Text returns the current plain text in s.
func (s *TextEditState) Text() string {
	return string(utf16.Decode(s.units))
}

func (s *TextEditState) publish(notify bool) {
	cur := s.Text()
	s.lastSynced = cur
	if s.bound != nil && s.bound.Peek() != cur {
		s.bound.Set(cur)
	}
	shown := cur
	if shown == "" {
		shown = s.placeholder
	}
	if s.display != nil && s.display.Peek() != shown {
		s.display.Set(shown)
	}
	if notify && s.onChange != nil {
		s.onChange(cur)
	}
}

func (s *TextEditState) syncFromBound(placeholder string) {
	s.placeholder = placeholder
	if s.bound != nil {
		ext := s.bound.Peek()
		if ext != s.lastSynced {
			s.units = utf16.Encode([]rune(ext))
			n := len(s.units)
			s.sel = input.TextRange{Start: n, End: n}
			s.hasMarked = false
			s.marked = input.TextRange{}
			s.lastSynced = ext
		}
	}
	cur := s.Text()
	shown := cur
	if shown == "" {
		shown = s.placeholder
	}
	if s.display != nil && s.display.Peek() != shown {
		s.display.Set(shown)
	}
}

// SetText replaces the buffer contents cleanly without triggering stale external loops.
func (s *TextEditState) SetText(v string) {
	s.units = utf16.Encode([]rune(v))
	n := len(s.units)
	s.sel = input.TextRange{Start: n, End: n}
	s.hasMarked = false
	s.marked = input.TextRange{}
	s.publish(true)
}

// Clear empties the buffer and resets selection and composition state cleanly.
func (s *TextEditState) Clear() {
	s.units = s.units[:0]
	s.sel = input.TextRange{}
	s.hasMarked = false
	s.marked = input.TextRange{}
	s.publish(true)
}

// SetSelection sets the active UTF-16 selection range clamped to buffer bounds.
func (s *TextEditState) SetSelection(start, end int) {
	start, end = s.clamp(start), s.clamp(end)
	if end < start {
		start, end = end, start
	}
	s.sel = input.TextRange{Start: start, End: end}
}

// SelectAll selects the entire text buffer.
func (s *TextEditState) SelectAll() {
	s.sel = input.TextRange{Start: 0, End: len(s.units)}
}

// SelectedText returns the currently selected substring.
func (s *TextEditState) SelectedText() string {
	a, b := s.clamp(s.sel.Start), s.clamp(s.sel.End)
	if b <= a {
		return ""
	}
	return string(utf16.Decode(s.units[a:b]))
}

// Insert inserts txt replacing any active selection.
func (s *TextEditState) Insert(txt string) {
	if s.readOnly {
		return
	}
	s.ReplaceText(nil, txt)
}

// Backspace deletes the selected range or the rune before the caret.
func (s *TextEditState) Backspace() {
	if s.readOnly || len(s.units) == 0 {
		return
	}
	if s.sel.End > s.sel.Start {
		s.units = slices.Delete(s.units, s.sel.Start, s.sel.End)
		s.sel.End = s.sel.Start
		s.publish(true)
		return
	}
	if s.sel.Start > 0 {
		prev := utf16PrevBoundary(s.units, s.sel.Start)
		s.units = slices.Delete(s.units, prev, s.sel.Start)
		s.sel = input.TextRange{Start: prev, End: prev}
		s.publish(true)
	}
}

// DeleteForward deletes the selected range or the rune after the caret.
func (s *TextEditState) DeleteForward() {
	if s.readOnly || len(s.units) == 0 {
		return
	}
	if s.sel.End > s.sel.Start {
		s.units = slices.Delete(s.units, s.sel.Start, s.sel.End)
		s.sel.End = s.sel.Start
		s.publish(true)
		return
	}
	if s.sel.Start < len(s.units) {
		nxt := utf16NextBoundary(s.units, s.sel.Start)
		s.units = slices.Delete(s.units, s.sel.Start, nxt)
		s.publish(true)
	}
}

// MoveLeft moves the caret or collapses/extends the selection leftward by one rune.
func (s *TextEditState) MoveLeft(extend bool) {
	if !extend {
		if s.sel.End > s.sel.Start {
			s.sel.End = s.sel.Start
			return
		}
		p := utf16PrevBoundary(s.units, s.sel.Start)
		s.sel = input.TextRange{Start: p, End: p}
		return
	}
	if s.sel.Start > 0 {
		s.sel.Start = utf16PrevBoundary(s.units, s.sel.Start)
	}
}

// MoveRight moves the caret or collapses/extends the selection rightward by one rune.
func (s *TextEditState) MoveRight(extend bool) {
	if !extend {
		if s.sel.End > s.sel.Start {
			s.sel.Start = s.sel.End
			return
		}
		p := utf16NextBoundary(s.units, s.sel.End)
		s.sel = input.TextRange{Start: p, End: p}
		return
	}
	if s.sel.End < len(s.units) {
		s.sel.End = utf16NextBoundary(s.units, s.sel.End)
	}
}

// MoveHome moves the caret or extends the selection to offset 0.
func (s *TextEditState) MoveHome(extend bool) {
	if extend {
		s.sel.Start = 0
	} else {
		s.sel = input.TextRange{}
	}
}

// MoveEnd moves the caret or extends the selection to the end of the buffer.
func (s *TextEditState) MoveEnd(extend bool) {
	n := len(s.units)
	if extend {
		s.sel.End = n
	} else {
		s.sel = input.TextRange{Start: n, End: n}
	}
}

// TextForRange implements input.TextInputClient.
func (s *TextEditState) TextForRange(r input.TextRange) (string, input.TextRange) {
	a, b := s.clamp(min(r.Start, r.End)), s.clamp(max(r.Start, r.End))
	return string(utf16.Decode(s.units[a:b])), input.TextRange{Start: a, End: b}
}

// Selection implements input.TextInputClient.
func (s *TextEditState) Selection() input.TextSelection {
	return input.TextSelection{Range: s.sel}
}

// MarkedRange implements input.TextInputClient.
func (s *TextEditState) MarkedRange() (input.TextRange, bool) {
	return s.marked, s.hasMarked
}

// ReplaceText implements input.TextInputClient.
func (s *TextEditState) ReplaceText(r *input.TextRange, txt string) {
	if s.readOnly {
		return
	}
	rep := s.sel
	if r != nil {
		rep = *r
	} else if s.hasMarked {
		rep = s.marked
	}
	a, b := s.clamp(min(rep.Start, rep.End)), s.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(txt))
	next := make([]uint16, 0, len(s.units)-(b-a)+len(ins))
	next = append(next, s.units[:a]...)
	next = append(next, ins...)
	next = append(next, s.units[b:]...)
	s.units = next
	caret := a + len(ins)
	s.sel = input.TextRange{Start: caret, End: caret}
	s.hasMarked = false
	s.marked = input.TextRange{}
	s.publish(true)
}

// SetMarkedText implements input.TextInputClient.
func (s *TextEditState) SetMarkedText(r *input.TextRange, txt string, sel input.TextRange) {
	if s.readOnly {
		return
	}
	rep := s.sel
	if r != nil {
		rep = *r
	} else if s.hasMarked {
		rep = s.marked
	}
	a, b := s.clamp(min(rep.Start, rep.End)), s.clamp(max(rep.Start, rep.End))
	ins := utf16.Encode([]rune(txt))
	next := make([]uint16, 0, len(s.units)-(b-a)+len(ins))
	next = append(next, s.units[:a]...)
	next = append(next, ins...)
	next = append(next, s.units[b:]...)
	s.units = next
	if len(ins) > 0 {
		s.hasMarked = true
		s.marked = input.TextRange{Start: a, End: a + len(ins)}
	} else {
		s.hasMarked = false
		s.marked = input.TextRange{}
	}
	s.sel = input.TextRange{
		Start: s.clamp(a + sel.Start),
		End:   s.clamp(a + sel.End),
	}
	s.publish(true)
}

// UnmarkText implements input.TextInputClient.
func (s *TextEditState) UnmarkText() {
	s.hasMarked = false
	s.marked = input.TextRange{}
}

// BoundsForRange implements input.TextInputClient using node-local DIP coordinates.
func (s *TextEditState) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	idx := s.clamp(r.Start)
	adv := s.charAdvance
	if adv <= 0 {
		adv = 8
	}
	lh := s.lineHeight
	if lh <= 0 {
		lh = 18
	}
	return geom.RectF{
		X: float64(idx) * float64(adv),
		Y: 0,
		W: 2,
		H: float64(lh),
	}, input.TextRange{Start: idx, End: idx}, true
}

// IndexForPoint implements input.TextInputClient using node-local DIP coordinates.
func (s *TextEditState) IndexForPoint(x, _ float64) (int, bool) {
	adv := float64(s.charAdvance)
	if adv <= 0 {
		adv = 8
	}
	if x <= 0 {
		return 0, true
	}
	idx := int((x + adv*0.5) / adv)
	return s.clamp(idx), true
}

// TextInputOpts configures a headless kit.TextInput control. Zero values leave
// visual styling entirely under the caller's control via the returned ui.Handle.
type TextInputOpts struct {
	State            *TextEditState
	Purpose          input.TextInputPurpose
	Placeholder      string
	Style            text.Style
	TextColor        ui.Color
	PlaceholderColor ui.Color
	ReadOnly         bool
	Disabled         bool
	Label            string
	OnChange         func(string)
	OnSubmit         func(string)
	ReadClipboard    func() string
	WriteClipboard   func(string)
	// Render overrides the inner text leaf when custom styling, caret, or
	// selection rendering is desired. display carries text or Placeholder.
	Render func(c *ui.Ctx, display *ui.State[string], state *TextEditState)
}

// TextInput creates a focusable, IME-aware, single-line headless text field
// backed by a persistent TextEditState and synced bidirectionally with value.
// Style size, padding, border, background, and focus ring directly on the returned Handle.
func TextInput(c *ui.Ctx, value *ui.State[string], opts ...TextInputOpts) ui.Handle {
	h := ui.Row(c)
	var o TextInputOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	edit := o.State
	if edit == nil {
		initStr := ""
		if value != nil {
			initStr = value.Peek()
		}
		edit = ui.Use(c, func() *TextEditState {
			return NewTextEditState(initStr)
		})
	}
	edit.bound = value
	edit.readOnly = o.ReadOnly
	edit.onChange = o.OnChange
	if o.Style.Size > 0 {
		edit.lineHeight = max(o.Style.Size*1.25, 14)
		edit.charAdvance = max(o.Style.Size*0.55, 6)
	}
	edit.syncFromBound(o.Placeholder)

	var states input.AccessStates
	if !o.Disabled {
		states |= input.AccessFocusable
	} else {
		states |= input.AccessDisabled
	}
	if o.ReadOnly {
		states |= input.AccessReadOnly
	}
	if o.Purpose == input.TextPurposeSearch {
		states |= input.AccessSearch
	}
	if o.Purpose == input.TextPurposePassword {
		states |= input.AccessPassword
	}

	readClip := o.ReadClipboard
	writeClip := o.WriteClipboard
	if readClip == nil {
		readClip = safeReadClipboardText
	}
	if writeClip == nil {
		writeClip = safeWriteClipboardText
	}

	h = h.
		Focusable().
		Disabled(o.Disabled).
		TextInput(edit, o.Purpose).
		Access(ui.Access{
			Role:        input.RoleTextField,
			Label:       o.Label,
			Value:       edit.Text(),
			Placeholder: o.Placeholder,
			States:      states,
			SelStart:    edit.sel.Start,
			SelEnd:      edit.sel.End,
		}).
		OnKeyDown(func(ev *ui.InputEvent) {
			if o.Disabled {
				return
			}
			cmd := ev.Mods&(input.ModSuper|input.ModCtrl) != 0
			shift := ev.Mods&input.ModShift != 0
			switch ev.Key {
			case input.KeyBackspace:
				edit.Backspace()
				ev.StopPropagation()
			case input.KeyDelete:
				edit.DeleteForward()
				ev.StopPropagation()
			case input.KeyLeft:
				edit.MoveLeft(shift)
				ev.StopPropagation()
			case input.KeyRight:
				edit.MoveRight(shift)
				ev.StopPropagation()
			case input.KeyHome:
				edit.MoveHome(shift)
				ev.StopPropagation()
			case input.KeyEnd:
				edit.MoveEnd(shift)
				ev.StopPropagation()
			case input.KeyEnter:
				if o.OnSubmit != nil {
					o.OnSubmit(edit.Text())
				}
				ev.StopPropagation()
			case input.KeyA:
				if cmd {
					edit.SelectAll()
					ev.StopPropagation()
				}
			case input.KeyC:
				if cmd {
					if sel := edit.SelectedText(); sel != "" {
						writeClip(sel)
					}
					ev.StopPropagation()
				}
			case input.KeyX:
				if cmd && !edit.readOnly {
					if sel := edit.SelectedText(); sel != "" {
						writeClip(sel)
						edit.ReplaceText(nil, "")
					}
					ev.StopPropagation()
				}
			case input.KeyV:
				if cmd && !edit.readOnly {
					if clip := readClip(); clip != "" {
						edit.ReplaceText(nil, clip)
					}
					ev.StopPropagation()
				}
			}
		}).
		Body(func() {
			if o.Render != nil {
				ui.Scope(c, func(c *ui.Ctx) {
					if value != nil {
						_ = value.Get(c)
						edit.syncFromBound(o.Placeholder)
					}
					o.Render(c, edit.display, edit)
				})
				return
			}
			ui.Scope(c, func(c *ui.Ctx) {
				if value != nil {
					_ = value.Get(c)
					edit.syncFromBound(o.Placeholder)
				}
				th := ui.TextState(c, edit.display, o.Style).NoWrap(true)
				if o.PlaceholderColor != (ui.Color{}) && edit.Text() == "" {
					th.Fg(o.PlaceholderColor)
				} else if o.TextColor != (ui.Color{}) {
					th.Fg(o.TextColor)
				}
			})
		})
	return h
}

func safeReadClipboardText() (out string) {
	defer func() { _ = recover() }()
	return clipboard.Clipboard.ReadText()
}

func safeWriteClipboardText(txt string) {
	defer func() { _ = recover() }()
	clipboard.Clipboard.WriteText(txt)
}
