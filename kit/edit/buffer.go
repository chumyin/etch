// Package edit provides pure headless text-editing primitives and components
// (`TextBuffer`, `TextInput`, `TextArea`, `NumberInput`) built on Etch's L1/L2
// text shaping, UTF-16 IME, pointer capture, and accessibility pipelines with
// zero hardcoded visual styling.
package edit

import (
	"slices"
	"strings"
	"unicode/utf16"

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

	marked         input.TextRange
	hasMarked      bool
	preMarkSnap    undoSnapshot
	hasPreMarkSnap bool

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

	layout          *text.Layout
	layoutDirty     bool
	shaper          func(displayText string) *text.Layout
	doc             *text.DocLayout
	docDirty        bool
	docText         string
	docParams       text.Params
	docSys          *text.System
	docParamsFn     func() text.Params
	scrollX         float32
	scrollY         float32
	originX         float32
	originY         float32
	lineHeight      float32
	charAdvance     float32
	bounds          text.Boundaries
	boundsValid     bool
	cachedText      string
	cachedTextValid bool
	bound           *ui.State[string]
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
		MaxUndo:         defaultMaxUndo,
		units:           u,
		runes:           r,
		anchor:          n,
		caret:           n,
		preferredCol:    -1,
		lineHeight:      18,
		charAdvance:     8,
		displayState:    ui.NewState(initial),
		rev:             ui.NewState[uint64](0),
		lastSynced:      initial,
		hasSynced:       true,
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
	b.cachedTextValid = false
	b.invalidateLayout()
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
	if b.cachedTextValid {
		return b.cachedText
	}
	b.cachedText = string(b.runes)
	b.cachedTextValid = true
	return b.cachedText
}

// DisplayText returns the rendered text (masked by MaskChar when non-zero).
func (b *TextBuffer) DisplayText() string {
	if b.MaskChar == 0 {
		return b.Text()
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

// DirectedRuneSelection returns the directed [anchor, caret] selection bounds
// in 0-based rune offsets. When reversed, caret < anchor.
func (b *TextBuffer) DirectedRuneSelection() (anchor, caret int) {
	return b.UTF16ToRune(b.clamp(b.anchor)), b.UTF16ToRune(b.clamp(b.caret))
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
	b.hasPreMarkSnap = false
	b.preMarkSnap = undoSnapshot{}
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
			b.hasPreMarkSnap = false
			b.preMarkSnap = undoSnapshot{}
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
	b.hasPreMarkSnap = false
	b.preMarkSnap = undoSnapshot{}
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
	b.cachedText = ""
	b.cachedTextValid = false
	b.invalidateLayout()
	b.anchor = 0
	b.caret = 0
	b.affinity = text.Downstream
	b.hasMarked = false
	b.marked = input.TextRange{}
	b.hasPreMarkSnap = false
	b.preMarkSnap = undoSnapshot{}
	b.hasPreferredX = false
	b.preferredCol = -1
	b.undoStack = b.undoStack[:0]
	b.redoStack = b.redoStack[:0]
	b.lastEditKind = editNone
	b.publish(true)
}

// SetLayout binds a shaped *text.Layout and viewport scroll/metrics to b.
func (b *TextBuffer) SetLayout(lay *text.Layout, scrollX, scrollY, lineHeight float32) {
	b.layout = lay
	b.layoutDirty = false
	b.doc = nil
	b.docDirty = false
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

func (b *TextBuffer) invalidateLayout() {
	b.layoutDirty = true
	b.docDirty = true
}

func (b *TextBuffer) setShaper(fn func(displayText string) *text.Layout) {
	b.shaper = fn
}

func (b *TextBuffer) setDocShaper(sys *text.System, paramsFn func() text.Params) {
	b.docSys = sys
	b.docParamsFn = paramsFn
}

const docLayoutThresholdBytes = 16 * 1024

func (b *TextBuffer) usableDocLayout() *text.DocLayout {
	if !b.Multiline || b.MaskChar != 0 || b.docSys == nil || b.docParamsFn == nil {
		return nil
	}
	disp := b.Text()
	if len(disp) < docLayoutThresholdBytes || !strings.ContainsRune(disp, '\n') {
		b.doc = nil
		b.docText = ""
		return nil
	}
	p := b.docParamsFn()
	if b.doc == nil || b.docParams != p {
		pInit := p
		pInit.Text = disp
		b.doc = text.NewDocLayout(b.docSys, pInit, nil)
		b.docParams = p
		b.docText = disp
		b.docDirty = false
		return b.doc
	}
	if b.docDirty || b.docText != disp {
		b.doc.ApplyStringDiff(b.docText, disp)
		b.docText = disp
		b.docDirty = false
	}
	return b.doc
}

func (b *TextBuffer) usableLayout() *text.Layout {
	if b.usableDocLayout() != nil {
		return nil
	}
	if (b.layoutDirty || b.layout == nil) && b.shaper != nil {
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
