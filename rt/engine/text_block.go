package engine

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/platform"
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
	Start int
	End   int
	Kind  text.Decoration
	Style text.LineStyle
	Param scene.ParamID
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
	Shade      text.Shade
	Opaque     bool
	// JoinedRuns coalesces opaque glyphs sharing font into translation-invariant runs
	// via text.System.GlyphRunRetained when possible.
	JoinedRuns bool
}

// TextBlock owns one retained text.Layout + ChunkID + ParamIDs inside a Surface.
// Editing text updates ONLY this TextBlock's ChunkID (zero root-tree rebuild), and
// recoloring updates only ParamTable in zero relayout / zero allocations.
type TextBlock struct {
	surf       *Surface
	sc         *scene.Scene
	sys        *text.System
	spec       TextBlockSpec
	layout     *text.Layout
	selChunk   scene.ChunkID
	chunk      scene.ChunkID
	caretChunk scene.ChunkID

	caretPrims      [1]scene.Primitive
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
	hasClipWin      bool
	layoutDirty     bool
	chunkDirty      bool
	overlayDirty    bool
}

// NewTextBlock constructs a retained TextBlock bound to s (laying out initial Params lazily or on Sync).
func NewTextBlock(s *Surface, spec TextBlockSpec) *TextBlock {
	var sc *scene.Scene
	var sys *text.System
	if s != nil {
		sc = s.sc
		if s.rt != nil {
			sys = s.rt.Text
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

// ChunkID returns the retained scene ChunkID owned by b.
func (b *TextBlock) ChunkID() scene.ChunkID { return b.chunk }

// Layout returns the cached text.Layout (rebuilding first if invalidated).
func (b *TextBlock) Layout() *text.Layout {
	if b.layoutDirty {
		b.rebuildLayout()
	}
	return b.layout
}

// SetText updates the block text (preserving layout params), dirtying only this block.
func (b *TextBlock) SetText(s string) bool {
	if b.spec.Params.Text == s && b.layout != nil && !b.layoutDirty {
		return false
	}
	b.spec.Params.Text = s
	b.layoutDirty = true
	b.chunkDirty = true
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
	return true
}

// SetParams replaces the full text.Params (font/width/wrap/spans) and marks dirty.
func (b *TextBlock) SetParams(p text.Params) {
	if b.spec.Params == p && b.layout != nil && !b.layoutDirty {
		return
	}
	b.spec.Params = p
	b.layoutDirty = true
	b.chunkDirty = true
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
	return true
}

// SetSelParam updates SelParam in place, dirtying only overlay selection chunks.
func (b *TextBlock) SetSelParam(p scene.ParamID) bool {
	if b == nil || b.spec.SelParam == p {
		return false
	}
	b.spec.SelParam = p
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
	return true
}

// SetCaretParam updates CaretParam in place, dirtying only overlay caret chunks.
func (b *TextBlock) SetCaretParam(p scene.ParamID) bool {
	if b == nil || b.spec.CaretParam == p {
		return false
	}
	b.spec.CaretParam = p
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
	return true
}

// SetOpaque updates glyph subpixel/opaque hinting in place without re-shaping.
func (b *TextBlock) SetOpaque(opaque bool) bool {
	if b == nil || b.spec.Opaque == opaque {
		return false
	}
	b.spec.Opaque = opaque
	b.chunkDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetOrigin updates the block's layer-local origin offset in DIPs.
func (b *TextBlock) SetOrigin(x, y float32) {
	if b.spec.OriginX == x && b.spec.OriginY == y {
		return
	}
	b.spec.OriginX = x
	b.spec.OriginY = y
	b.chunkDirty = true
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetZOrder updates the chunk ZOrder in place without re-emitting primitives.
func (b *TextBlock) SetZOrder(z int32) {
	if b.spec.ZOrder == z {
		return
	}
	b.spec.ZOrder = z
	if b.sc != nil {
		if b.selChunk.Valid() {
			b.sc.SetChunkLayer(b.selChunk, b.spec.Layer, z)
		}
		if b.chunk.Valid() {
			b.sc.SetChunkLayer(b.chunk, b.spec.Layer, z)
		}
		if b.caretChunk.Valid() {
			b.sc.SetChunkLayer(b.caretChunk, b.spec.Layer, z)
		}
	}
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetLayer updates the block's scene LayerID, updating chunks and re-encoding primitive layers.
func (b *TextBlock) SetLayer(layer scene.LayerID) {
	if b.spec.Layer == layer {
		return
	}
	b.spec.Layer = layer
	if b.sc != nil {
		if b.selChunk.Valid() {
			b.sc.SetChunkLayer(b.selChunk, layer, b.spec.ZOrder)
		}
		if b.chunk.Valid() {
			b.sc.SetChunkLayer(b.chunk, layer, b.spec.ZOrder)
		}
		if b.caretChunk.Valid() {
			b.sc.SetChunkLayer(b.caretChunk, layer, b.spec.ZOrder)
		}
	}
	b.chunkDirty = true
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetFgSpans replaces per-rune foreground color spans for b.
func (b *TextBlock) SetFgSpans(spans []TextColorSpan) {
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetBgSpans replaces per-rune background highlight spans for b (emitted before selection rects).
func (b *TextBlock) SetBgSpans(spans []TextBgSpan) {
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetDecorations replaces decoration spans for b.
func (b *TextBlock) SetDecorations(decs []TextDecorationSpan) {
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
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
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

func (b *TextBlock) rebuildLayout() {
	if b.sys == nil {
		b.layout = nil
		b.layoutDirty = false
		return
	}
	b.layout = b.sys.LayoutFrom(b.layout, b.spec.Params)
	b.layoutDirty = false
	b.chunkDirty = true
	b.overlayDirty = true
}

// Sync re-shapes only if needed and patches b's retained chunks in Scene
// (separating selection & caret overlays so selection/caret moves never
// re-emit visible glyph primitives). Returns true if any GPU chunk changed.
func (b *TextBlock) Sync() bool {
	if b == nil || b.sc == nil || b.sys == nil {
		return false
	}
	textGen := b.sys.Generation()
	if b.lastTextGen != textGen {
		b.layoutDirty = true
		b.chunkDirty = true
		b.overlayDirty = true
		b.lastTextGen = textGen
	}
	if b.layoutDirty || b.layout == nil {
		b.rebuildLayout()
	}
	scale := float32(1)
	if b.surf != nil && b.surf.scale > 0 {
		scale = b.surf.scale
	}
	var repackEpoch uint64
	if b.surf != nil && b.surf.rt != nil && b.surf.rt.AtlasPool != nil {
		repackEpoch = b.surf.rt.AtlasPool.RepackEpoch()
	}
	if b.lastScale != scale || b.lastRepackEpoch != repackEpoch {
		b.chunkDirty = true
		b.overlayDirty = true
	}
	l := b.layout
	hasSel := l != nil && len(l.Lines) > 0 && b.spec.SelParam != 0 && b.selEnd > b.selStart
	hasBg := l != nil && len(l.Lines) > 0 && len(b.bgSpans) > 0
	hasOverlaySel := hasSel || hasBg
	hasCaret := l != nil && b.caretShow && b.spec.CaretParam != 0
	needGlyphs := b.chunkDirty || !b.chunk.Valid()
	needOverlay := b.overlayDirty || (hasOverlaySel && !b.selChunk.Valid()) || (hasCaret && !b.caretChunk.Valid())
	if !needGlyphs && !needOverlay {
		return false
	}
	b.chunkDirty = false
	b.overlayDirty = false
	b.lastScale = scale
	b.lastRepackEpoch = repackEpoch

	firstLine, lastLine := 0, 0
	if l != nil && len(l.Lines) > 0 {
		firstLine, lastLine = 0, len(l.Lines)
		if b.hasClipWin {
			firstLine = sort.Search(len(l.Lines), func(i int) bool {
				return l.Lines[i].Y+l.Lines[i].Height > b.clipY0
			})
			lastLine = sort.Search(len(l.Lines), func(i int) bool {
				return l.Lines[i].Y >= b.clipY1
			})
		}
	}

	ox, oy := b.spec.OriginX, b.spec.OriginY
	changed := false
	// Maintain strict allocation order at b.spec.ZOrder: selChunk (bg -> sel) -> chunk (glyph -> deco) -> caretChunk.
	if needOverlay {
		var selPrims []scene.Primitive
		var selBuf []text.Rect
		if b.surf != nil {
			selPrims = b.surf.textSelScratch[:0]
			selBuf = b.surf.textRectScratch[:0]
		}
		if hasBg && firstLine < lastLine {
			bgIdx := 0
			for li := firstLine; li < lastLine; li++ {
				line := &l.Lines[li]
				for bgIdx < len(b.bgSpans) && b.bgSpans[bgIdx].End <= line.Start {
					bgIdx++
				}
				for bi := bgIdx; bi < len(b.bgSpans) && b.bgSpans[bi].Start < line.End; bi++ {
					sp := &b.bgSpans[bi]
					r0, r1 := max(sp.Start, line.Start), min(sp.End, line.End)
					if r1 <= r0 || (sp.Param == 0 && sp.InlineRGBA == 0) {
						continue
					}
					prevLen := len(selBuf)
					selBuf = l.AppendLineRangeRects(selBuf, li, r0, r1)
					for ri := prevLen; ri < len(selBuf); ri++ {
						rect := selBuf[ri]
						if b.hasClipWin && (rect.Y+rect.H+sp.PadY <= b.clipY0 || rect.Y-sp.PadY >= b.clipY1) {
							continue
						}
						pr := scene.RectPrimitive(b.spec.Layer, rect.X+ox, rect.Y-sp.PadY+oy, rect.W, rect.H+2*sp.PadY, sp.Radii, 0, sp.Param, 0)
						if sp.Param == 0 {
							pr.InlineColor = sp.InlineRGBA
							pr.Flags |= scene.PrimFlagInlineColor
						}
						selPrims = append(selPrims, pr)
					}
					selBuf = selBuf[:prevLen]
				}
			}
		}
		if hasSel {
			selBuf = l.AppendSelection(selBuf[:0], b.selStart, b.selEnd, false)
			for i := range selBuf {
				rect := selBuf[i]
				if b.hasClipWin && (rect.Y+rect.H <= b.clipY0 || rect.Y >= b.clipY1) {
					continue
				}
				selPrims = append(selPrims, scene.RectPrimitive(b.spec.Layer, rect.X+ox, rect.Y+oy, rect.W, rect.H, [4]float32{}, 0, b.spec.SelParam, 0))
			}
		}
		if b.selChunk.Valid() {
			if !b.sc.UpdateChunk(b.selChunk, selPrims) {
				b.selChunk = 0
			}
			changed = true
		}
		if !b.selChunk.Valid() && len(selPrims) > 0 {
			b.selChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, selPrims)
			// Re-allocate glyph/caret chunks strictly after newly allocated selChunk.
			if b.chunk.Valid() {
				b.sc.FreeChunk(b.chunk)
				b.chunk = 0
				needGlyphs = true
			}
			if b.caretChunk.Valid() {
				b.sc.FreeChunk(b.caretChunk)
				b.caretChunk = 0
			}
			changed = true
		}
		if b.surf != nil {
			b.surf.textSelScratch = selPrims[:0]
			b.surf.textRectScratch = selBuf[:0]
		}
	}

	if needGlyphs {
		var prims []scene.Primitive
		if b.surf != nil {
			prims = b.surf.textPrimScratch[:0]
		}
		if l != nil && len(l.Lines) > 0 {
			decIdx := 0
			for li := firstLine; li < lastLine; li++ {
				prims = b.appendLine(prims, l, li, scale)
				line := &l.Lines[li]
				for decIdx < len(b.decs) && b.decs[decIdx].End <= line.Start {
					decIdx++
				}
				for di := decIdx; di < len(b.decs) && b.decs[di].Start < line.End; di++ {
					dec := &b.decs[di]
					r0, r1 := max(dec.Start, line.Start), min(dec.End, line.End)
					if r1 <= r0 {
						continue
					}
					param := dec.Param
					if param == 0 {
						param = b.spec.FgParam
					}
					// Emit contiguous glyph runs overlapping [r0, r1) to handle RTL and multi-rune clusters cleanly.
					inSpan := false
					runStart := 0
					for k := range line.Glyphs {
						gl := &line.Glyphs[k]
						c0 := line.GlyphCluster(*gl)
						c1 := c0 + max(gl.Runes, 1)
						overlap := c0 < r1 && c1 > r0
						if overlap && !inSpan {
							runStart = k
							inSpan = true
						} else if !overlap && inSpan {
							prims = b.sys.AppendDecorations(prims, l, li, runStart, k, b.spec.Layer, param, b.spec.InlineRGBA, scale, dec.Kind, dec.Style)
							inSpan = false
						}
					}
					if inSpan {
						prims = b.sys.AppendDecorations(prims, l, li, runStart, len(line.Glyphs), b.spec.Layer, param, b.spec.InlineRGBA, scale, dec.Kind, dec.Style)
					}
				}
			}
		}
		if ox != 0 || oy != 0 {
			for i := range prims {
				prims[i].Bounds[0] += ox
				prims[i].Bounds[1] += oy
			}
		}
		if !b.chunk.Valid() || !b.sc.UpdateChunk(b.chunk, prims) {
			b.chunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, prims)
			if b.caretChunk.Valid() {
				b.sc.FreeChunk(b.caretChunk)
				b.caretChunk = 0
				needOverlay = true
			}
		}
		if b.surf != nil {
			b.surf.textPrimScratch = prims[:0]
			if b.surf.rt != nil && b.surf.rt.AtlasPool != nil && b.surf.rt.AtlasPool.Full() {
				b.chunkDirty = true
			}
		}
		changed = true
	}

	if needOverlay {
		var caretSlice []scene.Primitive
		if hasCaret {
			cx, cy, ch := l.CaretAt(b.caret)
			if ch > 0 && (!b.hasClipWin || (cy+ch > b.clipY0 && cy < b.clipY1)) {
				w := b.caretWidth
				if w <= 0 {
					w = 1.5
				}
				b.caretPrims[0] = scene.RectPrimitive(b.spec.Layer, cx+ox, cy+oy, w, ch, [4]float32{}, 0, b.spec.CaretParam, 0)
				caretSlice = b.caretPrims[:1]
			}
		}
		if len(caretSlice) == 0 {
			if b.caretChunk.Valid() {
				b.sc.FreeChunk(b.caretChunk)
				b.caretChunk = 0
				changed = true
			}
		} else {
			if !b.caretChunk.Valid() || !b.sc.UpdateChunk(b.caretChunk, caretSlice) {
				b.caretChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, caretSlice)
			}
			changed = true
		}
	}

	return changed
}

func (b *TextBlock) appendLine(dst []scene.Primitive, l *text.Layout, li int, scale float32) []scene.Primitive {
	if !b.spec.JoinedRuns || !b.spec.Opaque || len(l.Lines[li].Glyphs) <= 1 {
		if len(b.fgSpans) == 0 {
			return b.sys.AppendLinePrimitives(dst, l, li, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, scale, b.spec.Shade, b.spec.Opaque)
		}
		return b.sys.AppendLinePrimitivesSpanned(dst, l, li, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, b.fgSpans, scale, b.spec.Shade, b.spec.Opaque)
	}
	invScale := 1 / scale
	line := &l.Lines[li]
	var lineSpans []text.ColorSpan
	if len(b.fgSpans) > 0 {
		hi := sort.Search(len(b.fgSpans), func(i int) bool { return b.fgSpans[i].Start >= line.End })
		lineSpans = b.fgSpans[:hi]
	}
	spanCur := 0
	var ids [64]uint32
	var xs [64]float32
	for i := 0; i < len(line.Glyphs); {
		f := line.Glyphs[i].Font
		baseY := line.GlyphY(line.Glyphs[i])
		runParam, runRGBA := text.ResolveColorAt(lineSpans, line.GlyphCluster(line.Glyphs[i]), b.spec.FgParam, b.spec.InlineRGBA, &spanCur)
		j := i + 1
		for j < len(line.Glyphs) &&
			line.Glyphs[j].Font == f &&
			line.GlyphY(line.Glyphs[j]) == baseY &&
			line.Glyphs[j].Advance > 0 &&
			!line.Glyphs[j].Object &&
			j-i < 64 {
			if len(lineSpans) > 0 {
				np, nc := text.ResolveColorAt(lineSpans, line.GlyphCluster(line.Glyphs[j]), b.spec.FgParam, b.spec.InlineRGBA, &spanCur)
				if np != runParam || (runParam == 0 && nc != runRGBA) {
					break
				}
			}
			j++
		}
		if f != nil && !f.Color() && !line.Glyphs[i].Object && j-i > 1 && line.Glyphs[i].Advance > 0 {
			idS, xS := ids[:0], xs[:0]
			for k := i; k < j; k++ {
				idS = append(idS, line.Glyphs[k].ID)
				xS = append(xS, line.Glyphs[k].X*scale)
			}
			img := b.sys.GlyphRunRetained(f, idS, xS, scale, b.spec.Shade, b.spec.Opaque)
			if img.OK {
				flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
				if runParam == 0 {
					flags |= scene.PrimFlagInlineColor
				}
				gx := line.Glyphs[i].X + img.Left*invScale
				gy := baseY + img.Top*invScale
				gw := float32(img.W) * invScale
				gh := float32(img.H) * invScale
				pr := scene.GlyphPrimitive(
					b.spec.Layer, img.AtlasKind(), img.Page,
					gx, gy, gw, gh,
					float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
					flags, runParam,
				)
				pr.InlineColor = runRGBA
				dst = append(dst, pr)
				i = j
				continue
			}
		}
		for k := i; k < j; k++ {
			gl := &line.Glyphs[k]
			if gl.Font == nil || gl.Object {
				continue
			}
			img := b.sys.GlyphRetained(gl.Font, gl.ID, scale, b.spec.Shade, b.spec.Opaque)
			if !img.OK {
				b.chunkDirty = true
				continue
			}
			gp, gc := runParam, runRGBA
			flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
			if gp == 0 {
				flags |= scene.PrimFlagInlineColor
			}
			gx := gl.X + img.Left*invScale
			gy := line.GlyphY(*gl) + img.Top*invScale
			pr := scene.GlyphPrimitive(
				b.spec.Layer, img.AtlasKind(), img.Page,
				gx, gy, float32(img.W)*invScale, float32(img.H)*invScale,
				float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
				flags, gp,
			)
			pr.InlineColor = gc
			dst = append(dst, pr)
		}
		i = j
	}
	return dst
}

// LineAtRune delegates line lookup onto the cached Layout.
func (b *TextBlock) LineAtRune(runeIndex int) int {
	l := b.Layout()
	if l == nil {
		return -1
	}
	return l.LineAt(runeIndex)
}

// SyncIME pushes the caret geometry and selection snapshot to Surface.input().SetTextInput.
// layerOriginX and layerOriginY specify the block's parent layer origin in surface DIPs.
func (b *TextBlock) SyncIME(layerOriginX, layerOriginY float64, purpose geom.TextInputPurpose, active bool) {
	b.SyncIMEWithOptions(layerOriginX, layerOriginY, purpose, active, nil, false)
}

// SyncIMEWithOptions pushes the caret geometry, selection snapshot, and optional custom
// TextInputClient / NoInputMethod flag to Surface.input().SetTextInput.
// layerOriginX and layerOriginY specify the block's parent layer origin in surface DIPs.
func (b *TextBlock) SyncIMEWithOptions(layerOriginX, layerOriginY float64, purpose geom.TextInputPurpose, active bool, client geom.TextInputClient, noInputMethod bool) {
	if b == nil || b.surf == nil {
		return
	}
	input := b.surf.input()
	if input == nil {
		return
	}
	if !active {
		input.SetTextInput(platform.TextInputState{Active: false})
		return
	}
	l := b.Layout()
	var cx, cy, ch float32
	var runeLen int
	if l != nil {
		runeLen = len(l.Runes)
		cx, cy, ch = l.CaretAt(b.caret)
	} else {
		runeLen = utf8.RuneCountInString(b.spec.Params.Text)
	}
	if ch <= 0 {
		ch = b.spec.Params.Style.FontSize()
	}
	w := b.caretWidth
	if w <= 0 {
		w = 1
	}
	caretClamped := max(0, min(b.caret.Index, runeLen))
	selS := max(0, min(min(b.selStart, b.selEnd), runeLen))
	selE := max(0, min(max(b.selStart, b.selEnd), runeLen))
	if selS == selE {
		selS, selE = caretClamped, caretClamped
	}
	input.SetTextInput(platform.TextInputState{
		Active:  true,
		Purpose: purpose,
		Caret: platform.RectF{
			X: layerOriginX + float64(b.spec.OriginX) + float64(cx),
			Y: layerOriginY + float64(b.spec.OriginY) + float64(cy),
			W: float64(w),
			H: float64(ch),
		},
		Text:          b.spec.Params.Text,
		Start:         selS,
		End:           selE,
		Client:        client,
		NoInputMethod: noInputMethod,
	})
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
	if b.chunk != 0 {
		b.sc.FreeChunk(b.chunk)
		b.chunk = 0
	}
	if b.caretChunk != 0 {
		b.sc.FreeChunk(b.caretChunk)
		b.caretChunk = 0
	}
}

// keep math referenced cleanly for any clamp helpers.
var _ = math.Abs
