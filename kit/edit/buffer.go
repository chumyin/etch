// Package edit provides pure headless text-editing primitives and components
// (`TextBuffer`, `TextInput`, `TextArea`, `NumberInput`) built on Etch's L1/L2
// text shaping, UTF-16 IME, pointer capture, and accessibility pipelines with
// zero hardcoded visual styling.
package edit

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

const defaultMaxUndo = 100

type editKind uint8

const (
	editNone editKind = iota
	editInsert
	editBackspace
	editDelete
	editOther
)

type undoSnapshot struct {
	units    []uint16
	anchor   int
	caret    int
	affinity text.Affinity
}

// TextBuffer is a headless UTF-16/rune text editing controller implementing
// input.TextInputClient with undo/redo coalescing, word/line/grapheme
// navigation, shaped *text.Layout geometry, and reactive ui.State[string] binding.
type TextBuffer struct {
	Multiline bool
	ReadOnly  bool
	MaxLength int  // max runes; 0 = unlimited
	MaskChar  rune // non-zero masks DisplayText while preserving real Text
	MaxUndo   int  // max undo snapshots; 0 defaults to 100, <0 disables undo
	Filter    func(string) string
	OnChange  func(string)

	units    []uint16
	runes    []rune
	anchor   int
	caret    int
	affinity text.Affinity

	marked    input.TextRange
	hasMarked bool

	preferredX    float32
	hasPreferredX bool
	preferredCol  int

	undoStack     []undoSnapshot
	redoStack     []undoSnapshot
	lastEditKind  editKind
	lastEditCaret int
	txDepth       int
	txBase        undoSnapshot
	txMutated     bool

	layout       *text.Layout
	layoutDirty  bool
	shaper       func(displayText string) *text.Layout
	scrollX      float32
	scrollY      float32
	originX      float32
	originY      float32
	lineHeight   float32
	charAdvance  float32
	bounds       text.Boundaries
	boundsValid  bool
	bound        *ui.State[string]
	displayState *ui.State[string]
	rev          *ui.State[uint64]
	placeholder  string
	lastSynced   string
	hasSynced    bool
}

// NewTextBuffer constructs a detached TextBuffer initialized with text and caret at end.
func NewTextBuffer(initial string) *TextBuffer {
	r := []rune(initial)
	u := utf16.Encode(r)
	n := len(u)
	return &TextBuffer{
		MaxUndo:      defaultMaxUndo,
		units:        u,
		runes:        r,
		anchor:       n,
		caret:        n,
		preferredCol: -1,
		lineHeight:   18,
		charAdvance:  8,
		displayState: ui.NewState(initial),
		rev:          ui.NewState[uint64](0),
		lastSynced:   initial,
		hasSynced:    true,
	}
}

func (b *TextBuffer) effectiveMaxUndo() int {
	if b.MaxUndo < 0 {
		return 0
	}
	if b.MaxUndo == 0 {
		return defaultMaxUndo
	}
	return b.MaxUndo
}

func (b *TextBuffer) effectiveLineHeight() float32 {
	if b.lineHeight > 0 {
		return b.lineHeight
	}
	return 18
}

func (b *TextBuffer) effectiveCharAdvance() float32 {
	if b.charAdvance > 0 {
		return b.charAdvance
	}
	return 8
}

func (b *TextBuffer) ensureState() {
	if b.displayState == nil {
		b.displayState = ui.NewState(b.DisplayText())
	}
	if b.rev == nil {
		b.rev = ui.NewState[uint64](0)
	}
}

func (b *TextBuffer) bumpRev() {
	if b.rev != nil {
		b.rev.Set(b.rev.Peek() + 1)
	}
}

func (b *TextBuffer) clamp(i int) int {
	return max(0, min(i, len(b.units)))
}

func isHighSurrogate(u uint16) bool { return u >= 0xD800 && u <= 0xDBFF }
func isLowSurrogate(u uint16) bool  { return u >= 0xDC00 && u <= 0xDFFF }

func snapUTF16Down(u []uint16, i int) int {
	if i <= 0 {
		return 0
	}
	if i >= len(u) {
		return len(u)
	}
	if isLowSurrogate(u[i]) && isHighSurrogate(u[i-1]) {
		return i - 1
	}
	return i
}

func snapUTF16Up(u []uint16, i int) int {
	if i <= 0 {
		return 0
	}
	if i >= len(u) {
		return len(u)
	}
	if isLowSurrogate(u[i]) && isHighSurrogate(u[i-1]) {
		return i + 1
	}
	return i
}

func utf16PrevRune(u []uint16, i int) int {
	if i <= 0 {
		return 0
	}
	i--
	if i > 0 && isLowSurrogate(u[i]) && isHighSurrogate(u[i-1]) {
		return i - 1
	}
	return i
}

func utf16NextRune(u []uint16, i int) int {
	if i >= len(u) {
		return len(u)
	}
	if i+1 < len(u) && isHighSurrogate(u[i]) && isLowSurrogate(u[i+1]) {
		return i + 2
	}
	return i + 1
}

func countRunesUTF16(u []uint16) int {
	n := 0
	for i := 0; i < len(u); n++ {
		i = utf16NextRune(u, i)
	}
	return n
}

func (b *TextBuffer) rebuildRunes() {
	b.runes = utf16.Decode(b.units)
	b.boundsValid = false
	b.layoutDirty = true
}

func (b *TextBuffer) ensureBoundaries() *text.Boundaries {
	if !b.boundsValid {
		b.bounds.Reset(b.runes)
		b.boundsValid = true
	}
	return &b.bounds
}

// UTF16ToRune converts a UTF-16 code unit offset in b to a rune index.
func (b *TextBuffer) UTF16ToRune(utf16Idx int) int {
	utf16Idx = snapUTF16Down(b.units, b.clamp(utf16Idx))
	r := 0
	for i := 0; i < utf16Idx; r++ {
		i = utf16NextRune(b.units, i)
	}
	return r
}

// RuneToUTF16 converts a rune index in b to a UTF-16 code unit offset.
func (b *TextBuffer) RuneToUTF16(runeIdx int) int {
	if runeIdx <= 0 {
		return 0
	}
	if runeIdx >= len(b.runes) {
		return len(b.units)
	}
	u := 0
	for i := 0; i < runeIdx && i < len(b.runes); i++ {
		if b.runes[i] > 0xFFFF {
			u += 2
		} else {
			u++
		}
	}
	return min(u, len(b.units))
}

// Text returns the real plain text stored in b.
func (b *TextBuffer) Text() string {
	return string(b.runes)
}

// DisplayText returns the rendered text (masked by MaskChar when non-zero).
func (b *TextBuffer) DisplayText() string {
	if b.MaskChar == 0 {
		return string(b.runes)
	}
	n := len(b.runes)
	if n == 0 {
		return ""
	}
	return strings.Repeat(string(b.MaskChar), n)
}

// Len returns the document length in UTF-16 code units.
func (b *TextBuffer) Len() int { return len(b.units) }

// RuneCount returns the document length in Unicode runes.
func (b *TextBuffer) RuneCount() int { return len(b.runes) }

// HasSelection reports whether a non-empty range is selected.
func (b *TextBuffer) HasSelection() bool { return b.anchor != b.caret }

func (b *TextBuffer) selBounds() (int, int) {
	a, e := b.clamp(b.anchor), b.clamp(b.caret)
	if e < a {
		return e, a
	}
	return a, e
}

// RuneSelection returns the ordered [start, end] selection range in rune indices.
func (b *TextBuffer) RuneSelection() [2]int {
	a, e := b.selBounds()
	return [2]int{b.UTF16ToRune(a), b.UTF16ToRune(e)}
}

// SelectedText returns the currently selected real substring.
func (b *TextBuffer) SelectedText() string {
	a, e := b.selBounds()
	if e <= a {
		return ""
	}
	return string(utf16.Decode(b.units[a:e]))
}

func (b *TextBuffer) normalizeInput(txt string) string {
	if txt == "" {
		return ""
	}
	if b.Multiline {
		if strings.ContainsRune(txt, '\r') {
			txt = strings.ReplaceAll(txt, "\r\n", "\n")
			txt = strings.ReplaceAll(txt, "\r", "\n")
		}
	} else {
		if strings.ContainsAny(txt, "\r\n") {
			txt = strings.ReplaceAll(txt, "\r\n", "")
			txt = strings.ReplaceAll(txt, "\r", "")
			txt = strings.ReplaceAll(txt, "\n", "")
		}
	}
	if b.Filter != nil {
		txt = b.Filter(txt)
	}
	return txt
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for idx := range s {
		if n == maxRunes {
			return s[:idx]
		}
		n++
	}
	return s
}

func (b *TextBuffer) snapshot() undoSnapshot {
	return undoSnapshot{
		units:    slices.Clone(b.units),
		anchor:   b.anchor,
		caret:    b.caret,
		affinity: b.affinity,
	}
}

func (b *TextBuffer) restoreSnapshot(s undoSnapshot) {
	b.units = slices.Clone(s.units)
	b.rebuildRunes()
	b.anchor = b.clamp(s.anchor)
	b.caret = b.clamp(s.caret)
	b.affinity = s.affinity
	b.hasMarked = false
	b.marked = input.TextRange{}
	b.hasPreferredX = false
	b.preferredCol = -1
	b.lastEditKind = editNone
}

func (b *TextBuffer) pushUndo(snap undoSnapshot) {
	maxU := b.effectiveMaxUndo()
	if maxU <= 0 {
		return
	}
	b.undoStack = append(b.undoStack, snap)
	if len(b.undoStack) > maxU {
		drop := len(b.undoStack) - maxU
		b.undoStack = append(b.undoStack[:0], b.undoStack[drop:]...)
	}
	b.redoStack = b.redoStack[:0]
}

func (b *TextBuffer) recordUndoBeforeEdit(kind editKind) {
	if b.txDepth > 0 {
		b.txMutated = true
		return
	}
	if b.effectiveMaxUndo() <= 0 {
		return
	}
	coalesce := false
	if (kind == editInsert || kind == editBackspace || kind == editDelete) &&
		b.lastEditKind == kind &&
		b.anchor == b.caret &&
		b.caret == b.lastEditCaret &&
		len(b.undoStack) > 0 {
		coalesce = true
	}
	if !coalesce {
		b.pushUndo(b.snapshot())
	} else {
		b.redoStack = b.redoStack[:0]
	}
	b.lastEditKind = kind
}

// BeginTransaction groups subsequent edits into a single undo entry until a
// matching CommitHistory call.
func (b *TextBuffer) BeginTransaction() {
	b.txDepth++
	if b.txDepth == 1 {
		b.txBase = b.snapshot()
		b.txMutated = false
	}
}

func (b *TextBuffer) breakCoalescing() {
	if b.txDepth == 0 {
		b.lastEditKind = editNone
	}
}

// CommitHistory closes an active transaction (pushing one undo snapshot if text
// changed) or, outside a transaction, breaks edit coalescing so the next edit
// starts a fresh undo snapshot.
func (b *TextBuffer) CommitHistory() {
	if b.txDepth > 0 {
		b.txDepth--
		if b.txDepth == 0 {
			if b.txMutated && !slices.Equal(b.txBase.units, b.units) {
				b.pushUndo(b.txBase)
			}
			b.txBase = undoSnapshot{}
			b.txMutated = false
			b.lastEditKind = editNone
		}
		return
	}
	b.lastEditKind = editNone
}

// CanUndo reports whether an undo snapshot is available.
func (b *TextBuffer) CanUndo() bool { return len(b.undoStack) > 0 }

// CanRedo reports whether a redo snapshot is available.
func (b *TextBuffer) CanRedo() bool { return len(b.redoStack) > 0 }

// Undo reverts the most recent edit or transaction.
func (b *TextBuffer) Undo() bool {
	if b.ReadOnly || len(b.undoStack) == 0 {
		return false
	}
	if b.txDepth > 0 {
		b.txDepth = 0
		b.txBase = undoSnapshot{}
		b.txMutated = false
	}
	b.redoStack = append(b.redoStack, b.snapshot())
	top := b.undoStack[len(b.undoStack)-1]
	b.undoStack[len(b.undoStack)-1] = undoSnapshot{}
	b.undoStack = b.undoStack[:len(b.undoStack)-1]
	b.restoreSnapshot(top)
	b.publish(true)
	return true
}

// Redo re-applies the most recently undone edit or transaction.
func (b *TextBuffer) Redo() bool {
	if b.ReadOnly || len(b.redoStack) == 0 {
		return false
	}
	if b.txDepth > 0 {
		b.txDepth = 0
		b.txBase = undoSnapshot{}
		b.txMutated = false
	}
	b.pushUndoRaw(b.snapshot())
	top := b.redoStack[len(b.redoStack)-1]
	b.redoStack[len(b.redoStack)-1] = undoSnapshot{}
	b.redoStack = b.redoStack[:len(b.redoStack)-1]
	b.restoreSnapshot(top)
	b.publish(true)
	return true
}

func (b *TextBuffer) pushUndoRaw(snap undoSnapshot) {
	maxU := b.effectiveMaxUndo()
	if maxU <= 0 {
		return
	}
	b.undoStack = append(b.undoStack, snap)
	if len(b.undoStack) > maxU {
		drop := len(b.undoStack) - maxU
		b.undoStack = append(b.undoStack[:0], b.undoStack[drop:]...)
	}
}

func (b *TextBuffer) publish(notify bool) {
	cur := b.Text()
	b.lastSynced = cur
	b.hasSynced = true
	if b.bound != nil && b.bound.Peek() != cur {
		b.bound.Set(cur)
	}
	b.syncDisplayState()
	b.bumpRev()
	if notify && b.OnChange != nil {
		b.OnChange(cur)
	}
}

func (b *TextBuffer) syncDisplayState() {
	if b.displayState == nil {
		return
	}
	shown := b.DisplayText()
	if shown == "" {
		shown = b.placeholder
	}
	if b.displayState.Peek() != shown {
		b.displayState.Set(shown)
	}
}

// BindState attaches a reactive ui.State[string] for bidirectional sync.
func (b *TextBuffer) BindState(st *ui.State[string]) {
	b.bound = st
}

// SyncFromState reconciles b with its bound ui.State[string], preserving cursor
// and selection when the external value matches lastSynced, and resetting cleanly
// when external code changes the state value.
func (b *TextBuffer) SyncFromState(placeholder string) {
	b.placeholder = placeholder
	if b.bound != nil {
		ext := b.bound.Peek()
		if !b.hasSynced || ext != b.lastSynced {
			norm := b.normalizeInput(ext)
			if b.MaxLength > 0 {
				norm = truncateRunes(norm, b.MaxLength)
			}
			b.units = utf16.Encode([]rune(norm))
			b.rebuildRunes()
			n := len(b.units)
			b.anchor = n
			b.caret = n
			b.affinity = text.Downstream
			b.hasMarked = false
			b.marked = input.TextRange{}
			b.hasPreferredX = false
			b.preferredCol = -1
			b.lastEditKind = editNone
			b.lastSynced = ext
			b.hasSynced = true
		}
	}
	b.syncDisplayState()
}

// SetText replaces the buffer contents programmatically and resets selection to end.
func (b *TextBuffer) SetText(v string) {
	v = b.normalizeInput(v)
	if b.MaxLength > 0 {
		v = truncateRunes(v, b.MaxLength)
	}
	b.units = utf16.Encode([]rune(v))
	b.rebuildRunes()
	n := len(b.units)
	b.anchor = n
	b.caret = n
	b.affinity = text.Downstream
	b.hasMarked = false
	b.marked = input.TextRange{}
	b.hasPreferredX = false
	b.preferredCol = -1
	b.undoStack = b.undoStack[:0]
	b.redoStack = b.redoStack[:0]
	b.lastEditKind = editNone
	b.publish(true)
}

// Clear empties the buffer and resets selection, marked text, and history.
func (b *TextBuffer) Clear() {
	b.units = b.units[:0]
	b.runes = b.runes[:0]
	b.boundsValid = false
	b.layoutDirty = true
	b.anchor = 0
	b.caret = 0
	b.affinity = text.Downstream
	b.hasMarked = false
	b.marked = input.TextRange{}
	b.hasPreferredX = false
	b.preferredCol = -1
	b.undoStack = b.undoStack[:0]
	b.redoStack = b.redoStack[:0]
	b.lastEditKind = editNone
	b.publish(true)
}

// SetSelection sets the active UTF-16 anchor and caret offsets.
func (b *TextBuffer) SetSelection(anchor, caret int) {
	b.SetSelectionWithAffinity(anchor, caret, text.Downstream)
}

// SetSelectionWithAffinity sets the UTF-16 anchor, caret, and caret affinity.
func (b *TextBuffer) SetSelectionWithAffinity(anchor, caret int, aff text.Affinity) {
	a := snapUTF16Down(b.units, b.clamp(anchor))
	c := snapUTF16Down(b.units, b.clamp(caret))
	if a != b.anchor || c != b.caret {
		b.breakCoalescing()
		b.bumpRev()
	}
	b.anchor = a
	b.caret = c
	b.affinity = aff
	b.hasPreferredX = false
	b.preferredCol = -1
}

// SetSelectionRunes sets the selection using rune indices.
func (b *TextBuffer) SetSelectionRunes(anchor, caret int) {
	b.SetSelection(b.RuneToUTF16(anchor), b.RuneToUTF16(caret))
}

func (b *TextBuffer) extendSelectionTo(caret int, aff text.Affinity) {
	c := snapUTF16Down(b.units, b.clamp(caret))
	if c != b.caret {
		b.breakCoalescing()
		b.bumpRev()
	}
	b.caret = c
	b.affinity = aff
	b.hasPreferredX = false
	b.preferredCol = -1
}

// SelectAll selects the entire buffer.
func (b *TextBuffer) SelectAll() {
	b.SetSelectionWithAffinity(0, len(b.units), text.Downstream)
}

// SelectWordAt selects the word surrounding utf16Idx.
func (b *TextBuffer) SelectWordAt(utf16Idx int) {
	if len(b.runes) == 0 {
		b.SetSelection(0, 0)
		return
	}
	rIdx := b.UTF16ToRune(utf16Idx)
	if rIdx >= len(b.runes) {
		rIdx = len(b.runes) - 1
	}
	bd := b.ensureBoundaries()
	s, e := bd.WordAt(rIdx)
	b.SetSelection(b.RuneToUTF16(s), b.RuneToUTF16(e))
}

// SelectLineAt selects the logical line surrounding utf16Idx.
func (b *TextBuffer) SelectLineAt(utf16Idx int) {
	if !b.Multiline {
		b.SelectAll()
		return
	}
	if len(b.runes) == 0 {
		b.SetSelection(0, 0)
		return
	}
	rIdx := min(max(0, b.UTF16ToRune(utf16Idx)), len(b.runes))
	if rIdx > 0 && rIdx == len(b.runes) && b.runes[rIdx-1] == '\n' {
		// At end after trailing newline: empty final line.
		u := len(b.units)
		b.SetSelection(u, u)
		return
	}
	start := rIdx
	for start > 0 && b.runes[start-1] != '\n' {
		start--
	}
	end := start
	for end < len(b.runes) && b.runes[end] != '\n' {
		end++
	}
	b.SetSelection(b.RuneToUTF16(start), b.RuneToUTF16(end))
}

// Insert inserts txt at the caret or replaces the active selection.
func (b *TextBuffer) Insert(txt string) {
	if b.ReadOnly {
		return
	}
	b.ReplaceText(nil, txt)
}

// Backspace deletes the active selection or the rune preceding the caret.
func (b *TextBuffer) Backspace() {
	if b.ReadOnly || len(b.units) == 0 {
		return
	}
	if b.HasSelection() {
		a, e := b.selBounds()
		b.recordUndoBeforeEdit(editOther)
		b.units = slices.Delete(b.units, a, e)
		b.rebuildRunes()
		b.anchor, b.caret = a, a
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
		return
	}
	if b.caret > 0 {
		prev := utf16PrevRune(b.units, b.caret)
		b.recordUndoBeforeEdit(editBackspace)
		b.units = slices.Delete(b.units, prev, b.caret)
		b.rebuildRunes()
		b.anchor, b.caret = prev, prev
		b.lastEditCaret = prev
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
	}
}

// DeleteForward deletes the active selection or the rune following the caret.
func (b *TextBuffer) DeleteForward() {
	if b.ReadOnly || len(b.units) == 0 {
		return
	}
	if b.HasSelection() {
		a, e := b.selBounds()
		b.recordUndoBeforeEdit(editOther)
		b.units = slices.Delete(b.units, a, e)
		b.rebuildRunes()
		b.anchor, b.caret = a, a
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
		return
	}
	if b.caret < len(b.units) {
		nxt := utf16NextRune(b.units, b.caret)
		b.recordUndoBeforeEdit(editDelete)
		b.units = slices.Delete(b.units, b.caret, nxt)
		b.rebuildRunes()
		b.anchor = b.caret
		b.lastEditCaret = b.caret
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
	}
}

// DeleteWordBackward deletes the active selection or from the caret back to the
// preceding word boundary.
func (b *TextBuffer) DeleteWordBackward() {
	if b.ReadOnly || len(b.units) == 0 {
		return
	}
	if b.HasSelection() {
		b.Backspace()
		return
	}
	if b.caret == 0 {
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	prevR := b.ensureBoundaries().PrevWord(rCaret)
	prev16 := b.RuneToUTF16(prevR)
	if prev16 < b.caret {
		b.recordUndoBeforeEdit(editOther)
		b.units = slices.Delete(b.units, prev16, b.caret)
		b.rebuildRunes()
		b.anchor, b.caret = prev16, prev16
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
	}
}

// DeleteWordForward deletes the active selection or from the caret forward to
// the next word boundary.
func (b *TextBuffer) DeleteWordForward() {
	if b.ReadOnly || len(b.units) == 0 {
		return
	}
	if b.HasSelection() {
		b.DeleteForward()
		return
	}
	if b.caret >= len(b.units) {
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	nxtR := b.ensureBoundaries().NextWord(rCaret)
	nxt16 := b.RuneToUTF16(nxtR)
	if nxt16 > b.caret {
		b.recordUndoBeforeEdit(editOther)
		b.units = slices.Delete(b.units, b.caret, nxt16)
		b.rebuildRunes()
		b.anchor = b.caret
		b.affinity = text.Downstream
		b.hasPreferredX = false
		b.preferredCol = -1
		b.publish(true)
	}
}

func (b *TextBuffer) moveCaretTo(target int, extend bool, aff text.Affinity) {
	target = snapUTF16Down(b.units, b.clamp(target))
	changed := target != b.caret || (!extend && b.anchor != target)
	if extend {
		b.caret = target
	} else {
		b.anchor = target
		b.caret = target
	}
	b.affinity = aff
	b.hasPreferredX = false
	b.preferredCol = -1
	if changed {
		b.breakCoalescing()
		b.bumpRev()
	}
}

// MoveLeft moves the caret left by one grapheme (or collapses selection when !extend).
func (b *TextBuffer) MoveLeft(extend bool) {
	if !extend && b.HasSelection() {
		a, _ := b.selBounds()
		b.moveCaretTo(a, false, text.Downstream)
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	prevR := b.ensureBoundaries().PrevGrapheme(rCaret)
	b.moveCaretTo(b.RuneToUTF16(prevR), extend, text.Downstream)
}

// MoveRight moves the caret right by one grapheme (or collapses selection when !extend).
func (b *TextBuffer) MoveRight(extend bool) {
	if !extend && b.HasSelection() {
		_, e := b.selBounds()
		b.moveCaretTo(e, false, text.Downstream)
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	nxtR := b.ensureBoundaries().NextGrapheme(rCaret)
	b.moveCaretTo(b.RuneToUTF16(nxtR), extend, text.Downstream)
}

// MoveWordLeft moves the caret to the start of the previous word.
func (b *TextBuffer) MoveWordLeft(extend bool) {
	rCaret := b.UTF16ToRune(b.caret)
	prevR := b.ensureBoundaries().PrevWord(rCaret)
	b.moveCaretTo(b.RuneToUTF16(prevR), extend, text.Downstream)
}

// MoveWordRight moves the caret to the end of the next word.
func (b *TextBuffer) MoveWordRight(extend bool) {
	rCaret := b.UTF16ToRune(b.caret)
	nxtR := b.ensureBoundaries().NextWord(rCaret)
	b.moveCaretTo(b.RuneToUTF16(nxtR), extend, text.Downstream)
}

// MoveDocStart moves the caret (or extends selection) to offset 0.
func (b *TextBuffer) MoveDocStart(extend bool) {
	b.moveCaretTo(0, extend, text.Downstream)
}

// MoveDocEnd moves the caret (or extends selection) to the end of the document.
func (b *TextBuffer) MoveDocEnd(extend bool) {
	b.moveCaretTo(len(b.units), extend, text.Downstream)
}

// MoveHome moves to the start of the current line (or document start in single-line mode).
func (b *TextBuffer) MoveHome(extend bool) {
	if !b.Multiline {
		b.MoveDocStart(extend)
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		li := lay.CaretLine(text.CaretPosition{Index: rCaret, Affinity: b.affinity})
		targetR := lay.Lines[li].Start
		b.moveCaretTo(b.RuneToUTF16(targetR), extend, text.Downstream)
		return
	}
	start := rCaret
	for start > 0 && b.runes[start-1] != '\n' {
		start--
	}
	b.moveCaretTo(b.RuneToUTF16(start), extend, text.Downstream)
}

// MoveEnd moves to the end of the current line (or document end in single-line mode).
func (b *TextBuffer) MoveEnd(extend bool) {
	if !b.Multiline {
		b.MoveDocEnd(extend)
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		li := lay.CaretLine(text.CaretPosition{Index: rCaret, Affinity: b.affinity})
		targetR := lay.Lines[li].End
		aff := text.Downstream
		if li+1 < len(lay.Lines) && lay.Lines[li+1].Start == targetR {
			aff = text.Upstream
		}
		b.moveCaretTo(b.RuneToUTF16(targetR), extend, aff)
		return
	}
	end := rCaret
	for end < len(b.runes) && b.runes[end] != '\n' {
		end++
	}
	b.moveCaretTo(b.RuneToUTF16(end), extend, text.Downstream)
}

// MoveUp moves the caret up one line, preserving preferred horizontal column.
func (b *TextBuffer) MoveUp(extend bool) {
	b.MoveLines(-1, extend)
}

// MoveDown moves the caret down one line, preserving preferred horizontal column.
func (b *TextBuffer) MoveDown(extend bool) {
	b.MoveLines(1, extend)
}

// MoveLines moves the caret vertically by delta lines while preserving preferred X column.
func (b *TextBuffer) MoveLines(delta int, extend bool) {
	if delta == 0 {
		return
	}
	if !b.Multiline {
		if delta < 0 {
			b.MoveDocStart(extend)
		} else {
			b.MoveDocEnd(extend)
		}
		return
	}
	rCaret := b.UTF16ToRune(b.caret)
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		pos := text.CaretPosition{Index: rCaret, Affinity: b.affinity}
		li := lay.CaretLine(pos)
		if !b.hasPreferredX {
			x, _, _ := lay.CaretAt(pos)
			b.preferredX = x
			b.hasPreferredX = true
		}
		targetLi := li + delta
		var target16 int
		var aff text.Affinity
		if targetLi < 0 {
			target16 = 0
			aff = text.Downstream
		} else if targetLi >= len(lay.Lines) {
			target16 = len(b.units)
			aff = text.Downstream
		} else {
			tl := lay.Lines[targetLi]
			newPos := lay.PositionAt(b.preferredX, tl.Y+tl.Height*0.5)
			target16 = b.RuneToUTF16(newPos.Index)
			aff = newPos.Affinity
		}
		changed := target16 != b.caret || (!extend && b.anchor != target16)
		if extend {
			b.caret = target16
		} else {
			b.anchor = target16
			b.caret = target16
		}
		b.affinity = aff
		if changed {
			b.CommitHistory()
			b.bumpRev()
		}
		return
	}

	// Fallback logical-line navigation when no shaped layout is bound.
	lineStarts := b.logicalLineStarts()
	lineIdx := 0
	for i := 1; i < len(lineStarts); i++ {
		if lineStarts[i] <= rCaret {
			lineIdx = i
		} else {
			break
		}
	}
	col := rCaret - lineStarts[lineIdx]
	if b.preferredCol < 0 {
		b.preferredCol = col
	}
	targetLine := lineIdx + delta
	var targetR int
	if targetLine < 0 {
		targetR = 0
	} else if targetLine >= len(lineStarts) {
		targetR = len(b.runes)
	} else {
		ls := lineStarts[targetLine]
		le := len(b.runes)
		if targetLine+1 < len(lineStarts) {
			le = lineStarts[targetLine+1] - 1 // exclude '\n'
		}
		targetR = min(ls+b.preferredCol, le)
	}
	target16 := b.RuneToUTF16(targetR)
	changed := target16 != b.caret || (!extend && b.anchor != target16)
	if extend {
		b.caret = target16
	} else {
		b.anchor = target16
		b.caret = target16
	}
	b.affinity = text.Downstream
	if changed {
		b.breakCoalescing()
		b.bumpRev()
	}
}

func (b *TextBuffer) logicalLineStarts() []int {
	starts := []int{0}
	for i, r := range b.runes {
		if r == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// LineCount returns the number of lines in the shaped layout (or logical lines).
func (b *TextBuffer) LineCount() int {
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		return len(lay.Lines)
	}
	return len(b.logicalLineStarts())
}

// TextForRange implements input.TextInputClient.
func (b *TextBuffer) TextForRange(r input.TextRange) (string, input.TextRange) {
	a := snapUTF16Down(b.units, b.clamp(min(r.Start, r.End)))
	e := snapUTF16Up(b.units, b.clamp(max(r.Start, r.End)))
	return string(utf16.Decode(b.units[a:e])), input.TextRange{Start: a, End: e}
}

// Selection implements input.TextInputClient.
func (b *TextBuffer) Selection() input.TextSelection {
	a, e := b.selBounds()
	return input.TextSelection{
		Range:    input.TextRange{Start: a, End: e},
		Reversed: b.caret < b.anchor,
	}
}

// MarkedRange implements input.TextInputClient.
func (b *TextBuffer) MarkedRange() (input.TextRange, bool) {
	return b.marked, b.hasMarked
}

// ReplaceText implements input.TextInputClient.
func (b *TextBuffer) ReplaceText(r *input.TextRange, txt string) {
	if b.ReadOnly {
		return
	}
	rep := b.Selection().Range
	if r != nil {
		rep = *r
	} else if b.hasMarked {
		rep = b.marked
	}
	a := snapUTF16Down(b.units, b.clamp(min(rep.Start, rep.End)))
	e := snapUTF16Up(b.units, b.clamp(max(rep.Start, rep.End)))

	txt = b.normalizeInput(txt)
	if b.MaxLength > 0 {
		removedRunes := countRunesUTF16(b.units[a:e])
		avail := b.MaxLength - (len(b.runes) - removedRunes)
		if avail <= 0 {
			txt = ""
		} else {
			txt = truncateRunes(txt, avail)
		}
	}

	if a == e && txt == "" {
		if b.hasMarked {
			b.hasMarked = false
			b.marked = input.TextRange{}
			b.bumpRev()
		}
		return
	}

	kind := editOther
	if a == e && utf8.RuneCountInString(txt) == 1 && !b.hasMarked {
		kind = editInsert
	}
	b.recordUndoBeforeEdit(kind)

	ins := utf16.Encode([]rune(txt))
	next := make([]uint16, 0, len(b.units)-(e-a)+len(ins))
	next = append(next, b.units[:a]...)
	next = append(next, ins...)
	next = append(next, b.units[e:]...)
	b.units = next
	b.rebuildRunes()

	caret := a + len(ins)
	b.anchor, b.caret = caret, caret
	b.lastEditCaret = caret
	b.affinity = text.Downstream
	b.hasMarked = false
	b.marked = input.TextRange{}
	b.hasPreferredX = false
	b.preferredCol = -1
	b.publish(true)
}

// SetMarkedText implements input.TextInputClient.
func (b *TextBuffer) SetMarkedText(r *input.TextRange, txt string, sel input.TextRange) {
	if b.ReadOnly {
		return
	}
	rep := b.Selection().Range
	if r != nil {
		rep = *r
	} else if b.hasMarked {
		rep = b.marked
	}
	a := snapUTF16Down(b.units, b.clamp(min(rep.Start, rep.End)))
	e := snapUTF16Up(b.units, b.clamp(max(rep.Start, rep.End)))

	if !b.hasMarked && a < e {
		b.recordUndoBeforeEdit(editOther)
	}

	ins := utf16.Encode([]rune(txt))
	next := make([]uint16, 0, len(b.units)-(e-a)+len(ins))
	next = append(next, b.units[:a]...)
	next = append(next, ins...)
	next = append(next, b.units[e:]...)
	b.units = next
	b.rebuildRunes()

	if len(ins) > 0 {
		b.hasMarked = true
		b.marked = input.TextRange{Start: a, End: a + len(ins)}
	} else {
		b.hasMarked = false
		b.marked = input.TextRange{}
	}
	s16 := snapUTF16Down(b.units, b.clamp(a+sel.Start))
	e16 := snapUTF16Down(b.units, b.clamp(a+sel.End))
	b.anchor = s16
	b.caret = e16
	b.affinity = text.Downstream
	b.hasPreferredX = false
	b.preferredCol = -1
	b.publish(a != e || len(ins) > 0)
}

// UnmarkText implements input.TextInputClient.
func (b *TextBuffer) UnmarkText() {
	if b.hasMarked {
		b.hasMarked = false
		b.marked = input.TextRange{}
		b.bumpRev()
	}
}

// SetLayout binds a shaped *text.Layout and viewport scroll/metrics to b.
func (b *TextBuffer) SetLayout(lay *text.Layout, scrollX, scrollY, lineHeight float32) {
	b.layout = lay
	b.layoutDirty = false
	b.scrollX = scrollX
	b.scrollY = scrollY
	if lineHeight > 0 {
		b.lineHeight = lineHeight
	} else if lay != nil && len(lay.Lines) > 0 && lay.Lines[0].Height > 0 {
		b.lineHeight = lay.Lines[0].Height
	}
	if lay != nil && lay.Params.Style.Size > 0 {
		b.charAdvance = max(lay.Params.Style.Size*0.55, 6)
	}
}

// SetOrigin sets the node-local offset of the text content origin (e.g. padding).
func (b *TextBuffer) SetOrigin(ox, oy float32) {
	b.originX = ox
	b.originY = oy
}

// SetCharAdvance sets the fallback monospace advance used when no layout is bound.
func (b *TextBuffer) SetCharAdvance(adv float32) {
	if adv > 0 {
		b.charAdvance = adv
	}
}

func (b *TextBuffer) setShaper(fn func(displayText string) *text.Layout) {
	b.shaper = fn
}

func (b *TextBuffer) usableLayout() *text.Layout {
	if b.layoutDirty && b.shaper != nil {
		b.layout = b.shaper(b.DisplayText())
		b.layoutDirty = false
	}
	if b.layout == nil || len(b.layout.Runes) != len(b.runes) {
		return nil
	}
	if b.MaskChar == 0 && len(b.runes) > 0 && !slices.Equal(b.layout.Runes, b.runes) {
		return nil
	}
	return b.layout
}

func (b *TextBuffer) caretRectAt(rIdx int, aff text.Affinity) geom.RectF {
	lh := b.effectiveLineHeight()
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		x, y, h := lay.CaretAt(text.CaretPosition{Index: rIdx, Affinity: aff})
		if h <= 0 {
			h = lh
		}
		return geom.RectF{
			X: float64(x - b.scrollX),
			Y: float64(y - b.scrollY),
			W: 2,
			H: float64(h),
		}
	}
	adv := b.effectiveCharAdvance()
	if !b.Multiline {
		return geom.RectF{
			X: float64(rIdx)*float64(adv) - float64(b.scrollX),
			Y: -float64(b.scrollY),
			W: 2,
			H: float64(lh),
		}
	}
	starts := b.logicalLineStarts()
	lineIdx := 0
	for i := 1; i < len(starts); i++ {
		if starts[i] <= rIdx {
			lineIdx = i
		} else {
			break
		}
	}
	col := rIdx - starts[lineIdx]
	return geom.RectF{
		X: float64(col)*float64(adv) - float64(b.scrollX),
		Y: float64(lineIdx)*float64(lh) - float64(b.scrollY),
		W: 2,
		H: float64(lh),
	}
}

// CaretRect returns the caret rectangle in text-content coordinates (with scroll subtracted).
func (b *TextBuffer) CaretRect() geom.RectF {
	return b.caretRectAt(b.UTF16ToRune(b.caret), b.affinity)
}

// SelectionRects returns the selection highlight rectangles in text-content coordinates.
func (b *TextBuffer) SelectionRects() []geom.RectF {
	if !b.HasSelection() {
		return nil
	}
	rs := b.RuneSelection()
	if rs[0] == rs[1] {
		return nil
	}
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		rects := lay.SelectionVisual(rs[0], rs[1], false)
		out := make([]geom.RectF, len(rects))
		for i, r := range rects {
			out[i] = geom.RectF{
				X: float64(r.X - b.scrollX),
				Y: float64(r.Y - b.scrollY),
				W: float64(r.W),
				H: float64(r.H),
			}
		}
		return out
	}
	lh := b.effectiveLineHeight()
	adv := b.effectiveCharAdvance()
	if !b.Multiline {
		return []geom.RectF{{
			X: float64(rs[0])*float64(adv) - float64(b.scrollX),
			Y: -float64(b.scrollY),
			W: float64(rs[1]-rs[0]) * float64(adv),
			H: float64(lh),
		}}
	}
	starts := b.logicalLineStarts()
	var out []geom.RectF
	for li, ls := range starts {
		le := len(b.runes)
		if li+1 < len(starts) {
			le = starts[li+1] - 1
		}
		if le < rs[0] || ls >= rs[1] {
			continue
		}
		a := max(ls, rs[0])
		z := min(le, rs[1])
		w := float64(z-a) * float64(adv)
		if z == le && li+1 < len(starts) && rs[1] > le {
			w += float64(adv) * 0.5
		}
		if w <= 0 {
			continue
		}
		out = append(out, geom.RectF{
			X: float64(a-ls)*float64(adv) - float64(b.scrollX),
			Y: float64(li)*float64(lh) - float64(b.scrollY),
			W: w,
			H: float64(lh),
		})
	}
	return out
}

func (b *TextBuffer) positionForLocalPoint(x, y float32) (int, text.Affinity) {
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		pos := lay.PositionAt(x+b.scrollX, y+b.scrollY)
		return b.RuneToUTF16(pos.Index), pos.Affinity
	}
	adv := b.effectiveCharAdvance()
	lh := b.effectiveLineHeight()
	lx := x + b.scrollX
	ly := y + b.scrollY
	if !b.Multiline {
		if lx <= 0 {
			return 0, text.Downstream
		}
		rIdx := min(int((lx+adv*0.5)/adv), len(b.runes))
		return b.RuneToUTF16(rIdx), text.Downstream
	}
	starts := b.logicalLineStarts()
	li := 0
	if ly > 0 && lh > 0 {
		li = min(int(ly/lh), len(starts)-1)
	}
	ls := starts[li]
	le := len(b.runes)
	if li+1 < len(starts) {
		le = starts[li+1] - 1
	}
	col := 0
	if lx > 0 {
		col = min(int((lx+adv*0.5)/adv), le-ls)
	}
	return b.RuneToUTF16(ls + col), text.Downstream
}

// IndexForLocalPoint hit-tests a text-content local point and returns a UTF-16 offset.
func (b *TextBuffer) IndexForLocalPoint(x, y float32) int {
	idx, _ := b.positionForLocalPoint(x, y)
	return idx
}

// BoundsForRange implements input.TextInputClient using node-local DIP coordinates.
func (b *TextBuffer) BoundsForRange(r input.TextRange) (geom.RectF, input.TextRange, bool) {
	a := snapUTF16Down(b.units, b.clamp(min(r.Start, r.End)))
	e := snapUTF16Up(b.units, b.clamp(max(r.Start, r.End)))
	ra, re := b.UTF16ToRune(a), b.UTF16ToRune(e)
	if ra == re {
		aff := text.Downstream
		if a == b.caret {
			aff = b.affinity
		}
		rect := b.caretRectAt(ra, aff)
		rect.X += float64(b.originX)
		rect.Y += float64(b.originY)
		return rect, input.TextRange{Start: a, End: a}, true
	}
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		rects := lay.SelectionVisual(ra, re, false)
		if len(rects) > 0 {
			u := rects[0]
			for _, rc := range rects[1:] {
				x0 := min(u.X, rc.X)
				y0 := min(u.Y, rc.Y)
				x1 := max(u.X+u.W, rc.X+rc.W)
				y1 := max(u.Y+u.H, rc.Y+rc.H)
				u = text.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
			}
			return geom.RectF{
				X: float64(u.X - b.scrollX + b.originX),
				Y: float64(u.Y - b.scrollY + b.originY),
				W: float64(u.W),
				H: float64(u.H),
			}, input.TextRange{Start: a, End: e}, true
		}
	}
	startRect := b.caretRectAt(ra, text.Downstream)
	endRect := b.caretRectAt(re, text.Downstream)
	x0 := min(startRect.X, endRect.X) + float64(b.originX)
	y0 := min(startRect.Y, endRect.Y) + float64(b.originY)
	x1 := max(startRect.X+startRect.W, endRect.X+endRect.W) + float64(b.originX)
	y1 := max(startRect.Y+startRect.H, endRect.Y+endRect.H) + float64(b.originY)
	return geom.RectF{X: x0, Y: y0, W: max(x1-x0, 2), H: y1 - y0}, input.TextRange{Start: a, End: e}, true
}

// IndexForPoint implements input.TextInputClient using node-local DIP coordinates.
func (b *TextBuffer) IndexForPoint(x, y float64) (int, bool) {
	return b.IndexForLocalPoint(float32(x)-b.originX, float32(y)-b.originY), true
}

// LineBoxes returns logical-line accessibility bounding boxes in surface coordinates.
func (b *TextBuffer) LineBoxes(originX, originY float64) []input.AccessLineBox {
	ox := originX + float64(b.originX) - float64(b.scrollX)
	oy := originY + float64(b.originY) - float64(b.scrollY)
	if lay := b.usableLayout(); lay != nil && len(lay.Lines) > 0 {
		var out []input.AccessLineBox
		logical := 0
		hasCur := false
		var curMinX, curMinY, curMaxX, curMaxY float64
		flush := func() {
			if !hasCur {
				return
			}
			out = append(out, input.AccessLineBox{
				Line:  logical,
				Count: 0,
				Bounds: geom.RectF{
					X: ox + curMinX,
					Y: oy + curMinY,
					W: max(curMaxX-curMinX, 0),
					H: max(curMaxY-curMinY, 0),
				},
			})
			hasCur = false
		}
		for _, ln := range lay.Lines {
			lx0 := float64(ln.X)
			ly0 := float64(ln.Y)
			lx1 := float64(ln.X + ln.Width)
			ly1 := float64(ln.Y + ln.Height)
			if !hasCur {
				curMinX, curMinY, curMaxX, curMaxY = lx0, ly0, lx1, ly1
				hasCur = true
			} else {
				curMinX = min(curMinX, lx0)
				curMinY = min(curMinY, ly0)
				curMaxX = max(curMaxX, lx1)
				curMaxY = max(curMaxY, ly1)
			}
			if ln.End < len(lay.Runes) && lay.Runes[ln.End] == '\n' {
				flush()
				logical++
			}
		}
		flush()
		return out
	}

	starts := b.logicalLineStarts()
	lh := float64(b.effectiveLineHeight())
	adv := float64(b.effectiveCharAdvance())
	out := make([]input.AccessLineBox, len(starts))
	for i, ls := range starts {
		le := len(b.runes)
		if i+1 < len(starts) {
			le = starts[i+1] - 1
		}
		out[i] = input.AccessLineBox{
			Line:  i,
			Count: 0,
			Bounds: geom.RectF{
				X: ox,
				Y: oy + float64(i)*lh,
				W: float64(le-ls) * adv,
				H: lh,
			},
		}
	}
	return out
}
