package canvas

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/rt/engine"
)

// TextColorSpan overrides the glyph foreground ParamID (or InlineRGBA when Param == 0) over rune range [Start, End).
type TextColorSpan = text.ColorSpan

// TextBgSpan paints a background highlight behind rune range [Start, End) before selection and glyphs.
type TextBgSpan struct {
	Start      int
	End        int
	Param      scene.ParamID
	InlineRGBA uint32
	Radii      [4]float32
	PadY       float32
}

// TextDecorationSpan attaches an underline or strikethrough to rune range [Start, End).
type TextDecorationSpan struct {
	Start      int
	End        int
	Kind       text.Decoration
	Style      text.LineStyle
	Param      scene.ParamID
	InlineRGBA uint32
}

// TextBlockSpec configures a retained L1 TextBlock anchored to one ChunkID and LayerID.
type TextBlockSpec struct {
	Layer      scene.LayerID
	ZOrder     int32
	OriginX    float32
	OriginY    float32
	FgParam    scene.ParamID // 0 allocates or uses InlineRGBA
	SelParam   scene.ParamID
	CaretParam scene.ParamID
	InlineRGBA uint32
	Params     text.Params
	Source     *text.Source
	Shade      text.Shade
	Opaque     bool
	// JoinedRuns coalesces opaque glyphs sharing font into translation-invariant runs
	// via text.System.GlyphRunRetained when possible.
	JoinedRuns bool
	// OutlineCurves emits GPU-native analytical quadratic Bezier curve primitives
	// from font outlines instead of rasterized atlas bitmaps (for zoom+rotate layers).
	OutlineCurves bool
}

const (
	docAutoThresholdBytes = 16 * 1024
	defaultDocClipHeight  = float32(1200)
	docChunkBandLines     = 16
)

type docChunkEntry struct {
	paraIdx   int
	band      int
	chunk     scene.ChunkID
	gen       uint64
	paraY     float32
	firstLine int
	lastLine  int
	empty     bool
}

func shouldUseDocLayout(spec TextBlockSpec) bool {
	if spec.Source != nil {
		return true
	}
	p := spec.Params
	return len(p.Text) >= docAutoThresholdBytes &&
		strings.ContainsRune(p.Text, '\n') &&
		p.MaxLines == 0 &&
		p.Spans == "" &&
		p.Width > 0
}

// TextBlock owns one retained text.Layout (or lazy text.DocLayout) + ChunkID + ParamIDs inside a Surface.
// Editing text updates ONLY this TextBlock's ChunkID (zero root-tree rebuild), and
// recoloring updates only ParamTable in zero relayout / zero allocations.
type TextBlock struct {
	surf       *engine.Surface
	sc         *scene.Scene
	sys        *text.System
	spec       TextBlockSpec
	layout            *text.Layout
	prevLayout        *text.Layout
	doc               *text.DocLayout
	selChunk          scene.ChunkID
	chunk             scene.ChunkID
	docChunks         []docChunkEntry
	docChunksNext     []docChunkEntry
	caretChunk        scene.ChunkID
	docSynced         bool
	docChunksForceAll bool

	caretPrims      [1]scene.Primitive
	primScratch     []scene.Primitive
	selScratch      []scene.Primitive
	rectScratch     []text.Rect
	glyphCurves     map[glyphCurveKey]glyphCurveEntry
	glyphCurvesEpoch uint64
	fgSpans         []text.ColorSpan
	bgSpans         []TextBgSpan
	decs            []TextDecorationSpan
	selStart        int
	selEnd          int
	caret           text.CaretPosition
	caretWidth      float32
	caretShow       bool
	clipY0          float32
	clipY1          float32
	lastScale       float32
	lastRepackEpoch uint64
	lastTextGen     uint64
	simpleW         float32
	simpleH         float32
	simpleBaseline  float32
	simpleFast      bool
	hasClipWin      bool
	layoutDirty     bool
	chunkDirty      bool
	overlayDirty    bool
}

// NewTextBlock constructs a retained TextBlock bound to s (laying out initial Params lazily or on Sync).
func NewTextBlock(s *engine.Surface, spec TextBlockSpec) *TextBlock {
	var sc *scene.Scene
	var sys *text.System
	if s != nil {
		sc = s.Scene()
		if rt := s.Runtime(); rt != nil {
			sys = rt.Text
		}
	}
	if spec.CaretParam == 0 && spec.FgParam != 0 {
		spec.CaretParam = spec.FgParam
	}
	return &TextBlock{
		surf:         s,
		sc:           sc,
		sys:          sys,
		spec:         spec,
		caretWidth:   1.5,
		layoutDirty:  true,
		chunkDirty:   true,
		overlayDirty: true,
	}
}

func (b *TextBlock) useDocLayout() bool {
	return b != nil && (b.doc != nil || shouldUseDocLayout(b.spec))
}

func (b *TextBlock) activeWindow() (y0, y1 float32) {
	if b.hasClipWin {
		return b.clipY0, b.clipY1
	}
	return 0, defaultDocClipHeight
}

func (b *TextBlock) ensureDocLayout() *text.DocLayout {
	if b == nil || !shouldUseDocLayout(b.spec) {
		return nil
	}
	if b.doc == nil {
		b.doc = text.NewDocLayout(b.sys, b.spec.Params, b.spec.Source)
		b.layoutDirty = false
		return b.doc
	}
	if b.doc.SyncSource() {
		b.layout = nil
		b.chunkDirty = true
		b.overlayDirty = true
	}
	b.layoutDirty = false
	return b.doc
}

// DocLayout returns the active lazy DocLayout when b is backed by a Source or
// large multi-paragraph wrapped text, or nil for single-layout blocks.
func (b *TextBlock) DocLayout() *text.DocLayout {
	if b == nil || !shouldUseDocLayout(b.spec) {
		return nil
	}
	return b.ensureDocLayout()
}

// ChunkID returns the primary retained glyph scene ChunkID owned by b.
func (b *TextBlock) ChunkID() scene.ChunkID {
	if b == nil {
		return 0
	}
	if b.chunk.Valid() {
		return b.chunk
	}
	for i := range b.docChunks {
		if b.docChunks[i].chunk.Valid() {
			return b.docChunks[i].chunk
		}
	}
	return 0
}

// ChunkIDs appends all retained glyph ChunkIDs owned by b in paint order to dst.
func (b *TextBlock) ChunkIDs(dst []scene.ChunkID) []scene.ChunkID {
	if b == nil {
		return dst
	}
	if b.chunk.Valid() {
		dst = append(dst, b.chunk)
	}
	for i := range b.docChunks {
		if b.docChunks[i].chunk.Valid() {
			dst = append(dst, b.docChunks[i].chunk)
		}
	}
	return dst
}

// Params returns the current text.Params configured on b without triggering full layout.
func (b *TextBlock) Params() text.Params {
	if b == nil {
		return text.Params{}
	}
	return b.spec.Params
}

// FirstBaseline returns the baseline Y of the first line without forcing full-document layout.
func (b *TextBlock) FirstBaseline() float32 {
	if b == nil {
		return 0
	}
	if shouldUseDocLayout(b.spec) {
		doc := b.ensureDocLayout()
		if doc == nil {
			return 0
		}
		var baseline float32
		doc.ForEachVisibleLine(0, 128, func(_ int, _ int, _ float32, ln *text.Line) bool {
			baseline = ln.Baseline
			return false
		})
		return baseline
	}
	if b.simpleFast && !b.layoutDirty {
		return b.simpleBaseline
	}
	l := b.Layout()
	if l == nil || len(l.Lines) == 0 {
		return 0
	}
	return l.Lines[0].Baseline
}

// Layout returns the cached text.Layout (lazily materializing if backed by DocLayout).
func (b *TextBlock) Layout() *text.Layout {
	if b == nil {
		return nil
	}
	if shouldUseDocLayout(b.spec) {
		doc := b.ensureDocLayout()
		if doc == nil {
			return nil
		}
		if b.layout == nil || b.layoutDirty || (doc.Source() != nil && doc.Source().Version() != doc.Version()) {
			b.layout = doc.MaterializeLayout()
			b.layoutDirty = false
		}
		return b.layout
	}
	if b.layoutDirty || (b.simpleFast && b.layout == nil) {
		b.rebuildLayout()
	}
	return b.layout
}

// CachedSize returns the block's last known layout width and height in DIPs
// without consuming pending Source edits or triggering additional shaping.
func (b *TextBlock) CachedSize() (w, h float32) {
	if b == nil {
		return 0, 0
	}
	if b.doc != nil {
		return b.doc.CachedSize()
	}
	if b.simpleFast && !b.layoutDirty {
		return b.simpleW, b.simpleH
	}
	if b.layout != nil && !b.layoutDirty {
		return b.layout.Width, b.layout.Height
	}
	return b.Size()
}

// Size returns the block's layout width and height in DIPs. When backed by DocLayout,
// it shapes only the active visible window and reads TotalHeight from the Fenwick index.
func (b *TextBlock) Size() (w, h float32) {
	if b == nil {
		return 0, 0
	}
	if shouldUseDocLayout(b.spec) {
		doc := b.ensureDocLayout()
		if doc == nil {
			return 0, 0
		}
		y0, y1 := b.activeWindow()
		doc.EnsureWindow(y0, y1)
		return doc.Width(), doc.TotalHeight()
	}
	if b.simpleFast && !b.layoutDirty {
		return b.simpleW, b.simpleH
	}
	l := b.Layout()
	if l == nil {
		return 0, 0
	}
	return l.Width, l.Height
}

// HasContent reports whether the block holds non-empty text.
func (b *TextBlock) HasContent() bool {
	if b == nil {
		return false
	}
	if b.spec.Source != nil {
		return b.spec.Source.ByteLen() > 0
	}
	if b.doc != nil && b.doc.Source() != nil {
		return b.doc.Source().ByteLen() > 0
	}
	return b.spec.Params.Text != ""
}

// Source returns the mutable text.Source backing b, or nil when backed by Params.Text.
func (b *TextBlock) Source() *text.Source {
	if b == nil {
		return nil
	}
	return b.spec.Source
}

// SetSource attaches or replaces a mutable text.Source backing b.
func (b *TextBlock) SetSource(src *text.Source) {
	if b == nil {
		return
	}
	b.spec.Source = src
	b.layout = nil
	b.prevLayout = nil
	b.simpleFast = false
	b.simpleW, b.simpleH, b.simpleBaseline = 0, 0, 0
	if src != nil {
		if b.doc != nil {
			b.doc.SetSource(src)
		} else {
			b.doc = text.NewDocLayout(b.sys, b.spec.Params, src)
		}
		b.layoutDirty = false
	} else {
		if shouldUseDocLayout(b.spec) {
			b.doc = text.NewDocLayout(b.sys, b.spec.Params, nil)
		} else {
			b.doc = nil
		}
		b.layoutDirty = true
	}
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.overlayDirty = true
	b.markPaintDirty()
}

// NotifySourceEdit syncs dirty paragraph edits from the attached Source into DocLayout
// and marks only affected retained chunks dirty for the next Sync.
func (b *TextBlock) NotifySourceEdit() {
	if b == nil {
		return
	}
	if b.doc != nil {
		b.doc.SyncSource()
	}
	b.layout = nil
	b.prevLayout = nil
	b.simpleFast = false
	b.simpleW, b.simpleH, b.simpleBaseline = 0, 0, 0
	b.chunkDirty = true
	b.overlayDirty = true
	b.markPaintDirty()
}

// LineAtRune delegates line lookup onto the cached Layout.
func (b *TextBlock) LineAtRune(runeIndex int) int {
	l := b.Layout()
	if l == nil {
		return -1
	}
	return l.LineAt(runeIndex)
}

func (b *TextBlock) markPaintDirty() {
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

func (b *TextBlock) freeDocChunks() {
	if b == nil {
		return
	}
	if b.sc != nil {
		for i := range b.docChunks {
			if b.docChunks[i].chunk.Valid() {
				b.sc.FreeChunk(b.docChunks[i].chunk)
			}
		}
	}
	b.docChunks = b.docChunks[:0]
	b.docSynced = false
	b.docChunksForceAll = false
}

func (b *TextBlock) freeGlyphChunks() {
	if b == nil {
		return
	}
	if b.sc != nil && b.chunk.Valid() {
		b.sc.FreeChunk(b.chunk)
	}
	b.chunk = 0
	b.freeDocChunks()
}

func (b *TextBlock) hasGlyphChunks() bool {
	if b == nil {
		return false
	}
	if b.chunk.Valid() {
		return true
	}
	for i := range b.docChunks {
		if b.docChunks[i].chunk.Valid() {
			return true
		}
	}
	return false
}

func (b *TextBlock) updateChunkLayers(layer scene.LayerID, z int32) {
	if b.sc == nil {
		return
	}
	if b.selChunk.Valid() {
		b.sc.SetChunkLayer(b.selChunk, layer, z)
	}
	if b.chunk.Valid() {
		b.sc.SetChunkLayer(b.chunk, layer, z)
	}
	for i := range b.docChunks {
		if b.docChunks[i].chunk.Valid() {
			b.sc.SetChunkLayer(b.docChunks[i].chunk, layer, z)
		}
	}
	if b.caretChunk.Valid() {
		b.sc.SetChunkLayer(b.caretChunk, layer, z)
	}
}

// SyncPaintOrder visits the block's selection, glyph, and caret chunks in
// deterministic back-to-front order without re-emitting primitives.
func (b *TextBlock) SyncPaintOrder(sync *scene.ChunkOrderSync) {
	if b == nil || b.sc == nil || sync == nil {
		return
	}
	if b.selChunk.Valid() {
		sync.Visit(b.sc, b.selChunk)
	}
	if b.chunk.Valid() {
		sync.Visit(b.sc, b.chunk)
	}
	for i := range b.docChunks {
		if b.docChunks[i].chunk.Valid() {
			sync.Visit(b.sc, b.docChunks[i].chunk)
		}
	}
	if b.caretChunk.Valid() {
		sync.Visit(b.sc, b.caretChunk)
	}
}

// SetText updates the block text (preserving layout params), dirtying only this block.
func (b *TextBlock) SetText(s string) bool {
	if b.spec.Source == nil && b.spec.Params.Text == s && !b.layoutDirty && (b.layout != nil || b.doc != nil || b.simpleFast) {
		return false
	}
	oldText := b.spec.Params.Text
	hadSource := b.spec.Source != nil
	b.spec.Source = nil
	b.spec.Params.Text = s
	if b.layout != nil {
		b.prevLayout = b.layout
	}
	b.layout = nil
	b.simpleFast = false
	if !hadSource && b.doc != nil && shouldUseDocLayout(b.spec) {
		b.doc.ApplyStringDiff(oldText, s)
		b.layoutDirty = false
	} else {
		b.doc = nil
		b.layoutDirty = true
		b.docChunksForceAll = true
	}
	b.chunkDirty = true
	b.overlayDirty = true
	b.markPaintDirty()
	return true
}

// SetParams replaces the full text.Params (font/width/wrap/spans) and marks dirty.
func (b *TextBlock) SetParams(p text.Params) {
	if b.spec.Source == nil && b.spec.Params == p && !b.layoutDirty && (b.layout != nil || b.doc != nil || b.simpleFast) {
		return
	}
	oldParams := b.spec.Params
	oldText := oldParams.Text
	hadSource := b.spec.Source != nil
	textChanged := oldText != p.Text
	oldNoText := oldParams
	oldNoText.Text = ""
	newNoText := p
	newNoText.Text = ""
	nonTextChanged := oldNoText != newNoText
	b.spec.Params = p
	if b.layout != nil {
		b.prevLayout = b.layout
	}
	b.layout = nil
	b.simpleFast = false
	if shouldUseDocLayout(b.spec) {
		if b.doc != nil {
			if textChanged && !hadSource && b.spec.Source == nil {
				b.doc.ApplyStringDiff(oldText, p.Text)
			}
			if nonTextChanged {
				b.doc.SetParams(newNoText)
				b.docChunksForceAll = true
			}
		} else {
			b.docChunksForceAll = true
		}
		b.layoutDirty = false
	} else {
		b.doc = nil
		b.layoutDirty = true
		b.docChunksForceAll = true
	}
	b.chunkDirty = true
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetForeground updates FgParam's color inside ParamTable with ZERO relayout or chunk rewrite.
func (b *TextBlock) SetForeground(premulRGBA [4]float32) bool {
	if b.sc == nil || b.spec.FgParam == 0 {
		return false
	}
	entry, ok := b.sc.Params().Get(b.spec.FgParam)
	if !ok {
		return false
	}
	if entry.Color == premulRGBA {
		return true
	}
	entry.Color = premulRGBA
	ok = b.sc.Params().Set(b.spec.FgParam, entry)
	if ok && b.surf != nil {
		b.surf.MarkDirty(content.DirtyParam)
	}
	return ok
}

// SetColor updates FgParam and InlineRGBA in place without re-shaping or recreating
// the TextBlock, marking only chunkDirty so glyphs re-encode with the new color ref.
func (b *TextBlock) SetColor(fgParam scene.ParamID, inlineRGBA uint32) bool {
	if b == nil {
		return false
	}
	if b.spec.FgParam == fgParam && b.spec.InlineRGBA == inlineRGBA {
		return false
	}
	prevFg := b.spec.FgParam
	b.spec.FgParam = fgParam
	b.spec.InlineRGBA = inlineRGBA
	if b.spec.CaretParam == prevFg {
		b.spec.CaretParam = fgParam
		b.overlayDirty = true
	}
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.markPaintDirty()
	return true
}

// SetOutlineCurves toggles GPU-native outline curve emission for b without re-shaping text.
func (b *TextBlock) SetOutlineCurves(on bool) bool {
	if b == nil || b.spec.OutlineCurves == on {
		return false
	}
	b.spec.OutlineCurves = on
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.markPaintDirty()
	return true
}

// SetSelParam updates SelParam in place, dirtying only overlay selection chunks.
func (b *TextBlock) SetSelParam(p scene.ParamID) bool {
	if b == nil || b.spec.SelParam == p {
		return false
	}
	b.spec.SelParam = p
	b.overlayDirty = true
	b.markPaintDirty()
	return true
}

// SetCaretParam updates CaretParam in place, dirtying only overlay caret chunks.
func (b *TextBlock) SetCaretParam(p scene.ParamID) bool {
	if b == nil || b.spec.CaretParam == p {
		return false
	}
	b.spec.CaretParam = p
	b.overlayDirty = true
	b.markPaintDirty()
	return true
}

// SetOpaque updates glyph subpixel/opaque hinting in place without re-shaping.
func (b *TextBlock) SetOpaque(opaque bool) bool {
	if b == nil || b.spec.Opaque == opaque {
		return false
	}
	b.spec.Opaque = opaque
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.markPaintDirty()
	return true
}

// SetSelection updates [start, end) selection runes, caret rune index, and visibility
// without triggering relayout or re-emitting retained glyph primitives.
func (b *TextBlock) SetSelection(selStart, selEnd, caretRune int, showCaret bool) {
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}
	caret := text.CaretPosition{Index: caretRune, Affinity: text.Downstream}
	if b.selStart == selStart && b.selEnd == selEnd && b.caret == caret && b.caretShow == showCaret {
		return
	}
	b.selStart = selStart
	b.selEnd = selEnd
	b.caret = caret
	b.caretShow = showCaret
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetCaretPosition updates the caret position (including wrap/bidi affinity)
// and visibility without modifying selection or re-emitting glyph primitives.
func (b *TextBlock) SetCaretPosition(pos text.CaretPosition, showCaret bool) {
	if b.caret == pos && b.caretShow == showCaret {
		return
	}
	b.caret = pos
	b.caretShow = showCaret
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetOrigin updates the block's layer-local origin offset in DIPs.
func (b *TextBlock) SetOrigin(x, y float32) {
	if b.spec.OriginX == x && b.spec.OriginY == y {
		return
	}
	b.spec.OriginX = x
	b.spec.OriginY = y
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetZOrder updates the chunk ZOrder in place without re-emitting primitives.
func (b *TextBlock) SetZOrder(z int32) {
	if b.spec.ZOrder == z {
		return
	}
	b.spec.ZOrder = z
	b.updateChunkLayers(b.spec.Layer, z)
	b.markPaintDirty()
}

// SetLayer updates the block's scene LayerID, updating chunks and re-encoding primitive layers.
func (b *TextBlock) SetLayer(layer scene.LayerID) {
	if b.spec.Layer == layer {
		return
	}
	b.spec.Layer = layer
	b.updateChunkLayers(layer, b.spec.ZOrder)
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetFgSpans replaces per-rune foreground color spans for b, skipping work if unchanged.
func (b *TextBlock) SetFgSpans(spans []TextColorSpan) {
	if b == nil {
		return
	}
	if len(b.fgSpans) == 0 && len(spans) == 0 {
		return
	}
	if slices.Equal(b.fgSpans, spans) {
		return
	}
	b.fgSpans = append(b.fgSpans[:0], spans...)
	if !isSortedRange(len(b.fgSpans), func(i int) (int, int) { return b.fgSpans[i].Start, b.fgSpans[i].End }) {
		slices.SortStableFunc(b.fgSpans, func(a, c text.ColorSpan) int {
			if d := cmp.Compare(a.Start, c.Start); d != 0 {
				return d
			}
			return cmp.Compare(a.End, c.End)
		})
	}
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.markPaintDirty()
}

// SetColorSpans replaces per-rune foreground color spans for b.
func (b *TextBlock) SetColorSpans(spans []TextColorSpan) {
	b.SetFgSpans(spans)
}

// SetBgSpans replaces per-rune background highlight spans for b (emitted before selection rects).
func (b *TextBlock) SetBgSpans(spans []TextBgSpan) {
	if len(b.bgSpans) == 0 && len(spans) == 0 {
		return
	}
	if slices.Equal(b.bgSpans, spans) {
		return
	}
	b.bgSpans = append(b.bgSpans[:0], spans...)
	if !isSortedRange(len(b.bgSpans), func(i int) (int, int) { return b.bgSpans[i].Start, b.bgSpans[i].End }) {
		slices.SortStableFunc(b.bgSpans, func(a, c TextBgSpan) int {
			if d := cmp.Compare(a.Start, c.Start); d != 0 {
				return d
			}
			return cmp.Compare(a.End, c.End)
		})
	}
	b.overlayDirty = true
	b.markPaintDirty()
}

// SetDecorations replaces decoration spans for b.
func (b *TextBlock) SetDecorations(decs []TextDecorationSpan) {
	if len(b.decs) == 0 && len(decs) == 0 {
		return
	}
	if slices.Equal(b.decs, decs) {
		return
	}
	b.decs = append(b.decs[:0], decs...)
	if !isSortedRange(len(b.decs), func(i int) (int, int) { return b.decs[i].Start, b.decs[i].End }) {
		slices.SortStableFunc(b.decs, func(a, c TextDecorationSpan) int {
			if d := cmp.Compare(a.Start, c.Start); d != 0 {
				return d
			}
			return cmp.Compare(a.End, c.End)
		})
	}
	b.chunkDirty = true
	b.docChunksForceAll = true
	b.markPaintDirty()
}

func isSortedRange(n int, bounds func(i int) (int, int)) bool {
	if n <= 1 {
		return true
	}
	ps, pe := bounds(0)
	for i := 1; i < n; i++ {
		cs, ce := bounds(i)
		if cs < ps || (cs == ps && ce < pe) {
			return false
		}
		ps, pe = cs, ce
	}
	return true
}

// SetVisibleWindow restricts primitive emission to lines overlapping local DIP Y [y0, y1).
// Passing y1 <= y0 disables culling and emits all lines.
func (b *TextBlock) SetVisibleWindow(y0, y1 float32) {
	has := y1 > y0
	if b.hasClipWin == has && (!has || (b.clipY0 == y0 && b.clipY1 == y1)) {
		return
	}
	b.hasClipWin = has
	b.clipY0 = y0
	b.clipY1 = y1
	b.chunkDirty = true
	b.overlayDirty = true
	b.markPaintDirty()
}

func (b *TextBlock) rebuildLayout() {
	if b.sys == nil {
		b.layout = nil
		b.prevLayout = nil
		b.simpleFast = false
		b.layoutDirty = false
		return
	}
	prev := b.prevLayout
	if prev == nil {
		prev = b.layout
	}
	b.prevLayout = nil
	b.simpleFast = false
	b.layout = b.sys.LayoutFrom(prev, b.spec.Params)
	b.layoutDirty = false
	b.chunkDirty = true
	b.overlayDirty = true
}

// Free releases all ChunkIDs owned by b from Scene.
func (b *TextBlock) Free() {
	if b == nil || b.sc == nil {
		return
	}
	if b.selChunk != 0 {
		b.sc.FreeChunk(b.selChunk)
		b.selChunk = 0
	}
	b.freeGlyphChunks()
	if b.caretChunk != 0 {
		b.sc.FreeChunk(b.caretChunk)
		b.caretChunk = 0
	}
}

// ClearChunks releases retained Scene chunks without freeing b's spec or layout,
// marking b dirty so a subsequent Sync re-emits primitives on demand.
func (b *TextBlock) ClearChunks() {
	if b == nil || b.sc == nil {
		return
	}
	b.Free()
	b.chunkDirty = true
	b.overlayDirty = true
}

// Recycle releases retained Scene chunks and clears references on b while keeping
// its allocated struct and scratch slices reusable via Reinit.
func (b *TextBlock) Recycle() {
	if b == nil {
		return
	}
	b.Free()
	b.spec = TextBlockSpec{}
	b.layout = nil
	b.prevLayout = nil
	b.doc = nil
	b.simpleFast = false
	b.simpleW, b.simpleH, b.simpleBaseline = 0, 0, 0
	b.docSynced = false
	b.docChunksForceAll = false
	clear(b.glyphCurves)
	b.glyphCurvesEpoch = 0
	b.fgSpans = b.fgSpans[:0]
	b.bgSpans = b.bgSpans[:0]
	b.decs = b.decs[:0]
	b.selStart = 0
	b.selEnd = 0
	b.caret = text.CaretPosition{}
	if cap(b.primScratch) > 512 {
		b.primScratch = nil
	} else {
		b.primScratch = b.primScratch[:0]
	}
	b.caretWidth = 1.5
	b.caretShow = false
	b.clipY0 = 0
	b.clipY1 = 0
	b.lastScale = 0
	b.lastRepackEpoch = 0
	b.lastTextGen = 0
	b.hasClipWin = false
	b.layoutDirty = true
	b.chunkDirty = true
	b.overlayDirty = true
}

// Reinit rebinds a recycled TextBlock to s and spec without reallocating b or its scratch slices.
func (b *TextBlock) Reinit(s *engine.Surface, spec TextBlockSpec) {
	if b == nil {
		return
	}
	var sc *scene.Scene
	var sys *text.System
	if s != nil {
		sc = s.Scene()
		if rt := s.Runtime(); rt != nil {
			sys = rt.Text
		}
	}
	if spec.CaretParam == 0 && spec.FgParam != 0 {
		spec.CaretParam = spec.FgParam
	}
	b.surf = s
	b.sc = sc
	b.sys = sys
	b.spec = spec
	b.layout = nil
	b.prevLayout = nil
	b.doc = nil
	b.simpleFast = false
	b.simpleW, b.simpleH, b.simpleBaseline = 0, 0, 0
	b.docSynced = false
	b.docChunksForceAll = false
	b.fgSpans = b.fgSpans[:0]
	b.bgSpans = b.bgSpans[:0]
	b.decs = b.decs[:0]
	b.selStart = 0
	b.selEnd = 0
	b.caret = text.CaretPosition{}
	if cap(b.primScratch) > 512 {
		b.primScratch = nil
	} else {
		b.primScratch = b.primScratch[:0]
	}
	b.caretWidth = 1.5
	b.caretShow = false
	b.clipY0 = 0
	b.clipY1 = 0
	b.lastScale = 0
	b.lastRepackEpoch = 0
	b.lastTextGen = 0
	b.hasClipWin = false
	b.layoutDirty = true
	b.chunkDirty = true
	b.overlayDirty = true
}

// HasActiveOverlay reports whether b has an active selection or caret overlay.
func (b *TextBlock) HasActiveOverlay() bool {
	return b != nil && (b.caretShow || b.selEnd > b.selStart || len(b.bgSpans) > 0)
}

// HasChunks reports whether b currently owns any committed Scene chunk.
func (b *TextBlock) HasChunks() bool {
	return b != nil && (b.selChunk != 0 || b.caretChunk != 0 || b.hasGlyphChunks())
}
