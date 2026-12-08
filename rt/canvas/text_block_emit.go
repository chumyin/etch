package canvas

import (
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	sysinput "github.com/ekesti/etch/sys/input"
)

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
		b.docChunksForceAll = true
		b.overlayDirty = true
		b.prevLayout = nil
		b.simpleFast = false
		b.lastTextGen = textGen
	}
	scale := float32(1)
	var repackEpoch uint64
	if b.surf != nil {
		if sc := b.surf.Scale(); sc > 0 {
			scale = sc
		}
		if rt := b.surf.Runtime(); rt != nil && rt.AtlasPool != nil {
			repackEpoch = rt.AtlasPool.RepackEpoch()
		}
	}
	if b.lastScale != scale || b.lastRepackEpoch != repackEpoch {
		b.chunkDirty = true
		b.docChunksForceAll = true
		b.overlayDirty = true
	}

	if b.useDocLayout() {
		return b.syncDoc(scale, repackEpoch)
	}
	if len(b.docChunks) > 0 || b.docSynced {
		b.freeDocChunks()
	}

	canSimpleDirect := !b.spec.OutlineCurves &&
		!(b.spec.JoinedRuns && b.spec.Opaque) &&
		len(b.fgSpans) == 0 && len(b.bgSpans) == 0 && len(b.decs) == 0 &&
		!b.caretShow && b.selEnd <= b.selStart &&
		!b.hasClipWin && !b.selChunk.Valid() && !b.caretChunk.Valid()
	if b.simpleFast && !b.layoutDirty && !b.chunkDirty && !b.overlayDirty && b.chunk.Valid() && canSimpleDirect {
		return false
	}
	if canSimpleDirect && (b.layoutDirty || b.chunkDirty || !b.chunk.Valid()) && (b.layout == nil || b.layoutDirty) {
		if prims, w, h, base, ok := b.sys.AppendSimpleLinePrimitives(
			b.primScratch[:0],
			b.spec.Params,
			b.spec.Layer,
			b.spec.FgParam,
			b.spec.InlineRGBA,
			scale,
			b.spec.Shade,
			b.spec.Opaque,
		); ok {
			b.layout = nil
			b.prevLayout = nil
			b.simpleFast = true
			b.simpleW, b.simpleH, b.simpleBaseline = w, h, base
			b.layoutDirty = false
			b.chunkDirty = false
			b.overlayDirty = false
			b.lastScale = scale
			b.lastRepackEpoch = repackEpoch
			b.commitGlyphPrims(prims)
			return true
		}
	}

	if b.layoutDirty || b.layout == nil {
		b.rebuildLayout()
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

	firstLine, lastLine := b.visibleLineRange(l)
	changed := false

	// Maintain strict allocation order at b.spec.ZOrder: selChunk (bg -> sel) -> chunk (glyph -> deco) -> caretChunk.
	if needOverlay {
		recheckGlyphs, ovChanged := b.syncSelectionOverlay(l, firstLine, lastLine, hasBg, hasSel)
		if recheckGlyphs {
			needGlyphs = true
		}
		if ovChanged {
			changed = true
		}
	}

	if needGlyphs {
		recheckOverlay := b.syncGlyphChunk(l, firstLine, lastLine, scale)
		if recheckOverlay {
			needOverlay = true
		}
		changed = true
	}

	if needOverlay && b.syncCaretOverlay(l, hasCaret) {
		changed = true
	}

	return changed
}

func (b *TextBlock) syncDoc(scale float32, repackEpoch uint64) bool {
	doc := b.ensureDocLayout()
	if doc == nil {
		return false
	}
	hasContent := doc.ParagraphCount() > 0
	hasSel := hasContent && b.spec.SelParam != 0 && b.selEnd > b.selStart
	hasBg := hasContent && len(b.bgSpans) > 0
	hasOverlaySel := hasSel || hasBg
	hasCaret := hasContent && b.caretShow && b.spec.CaretParam != 0
	needGlyphs := b.chunkDirty || !b.docSynced
	needOverlay := b.overlayDirty || (hasOverlaySel && !b.selChunk.Valid()) || (hasCaret && !b.caretChunk.Valid())
	if !needGlyphs && !needOverlay {
		return false
	}
	b.chunkDirty = false
	b.overlayDirty = false
	b.lastScale = scale
	b.lastRepackEpoch = repackEpoch

	y0, y1 := b.activeWindow()
	doc.EnsureWindow(y0, y1)
	changed := false

	if needOverlay {
		recheckGlyphs, ovChanged := b.syncDocSelectionOverlay(doc, y0, y1, hasBg, hasSel)
		if recheckGlyphs {
			needGlyphs = true
		}
		if ovChanged {
			changed = true
		}
	}

	if needGlyphs {
		if b.syncDocGlyphChunk(doc, y0, y1, scale) {
			needOverlay = true
		}
		changed = true
	}

	if needOverlay && b.syncDocCaretOverlay(doc, y0, y1, hasCaret) {
		changed = true
	}

	return changed
}

func (b *TextBlock) visibleLineRange(l *text.Layout) (firstLine, lastLine int) {
	if l == nil || len(l.Lines) == 0 {
		return 0, 0
	}
	firstLine, lastLine = 0, len(l.Lines)
	if b.hasClipWin {
		firstLine = sort.Search(len(l.Lines), func(i int) bool {
			return l.Lines[i].Y+l.Lines[i].Height > b.clipY0
		})
		lastLine = sort.Search(len(l.Lines), func(i int) bool {
			return l.Lines[i].Y >= b.clipY1
		})
	}
	return firstLine, lastLine
}

func (b *TextBlock) commitSelectionPrims(selPrims []scene.Primitive, selBuf []text.Rect) (needGlyphs, changed bool) {
	if b.selChunk.Valid() {
		if !b.sc.UpdateChunk(b.selChunk, selPrims) {
			b.selChunk = 0
		}
		changed = true
	}
	if !b.selChunk.Valid() && len(selPrims) > 0 {
		b.selChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, selPrims)
		// Re-allocate glyph/caret chunks strictly after newly allocated selChunk.
		if b.hasGlyphChunks() || len(b.docChunks) > 0 {
			b.freeGlyphChunks()
			needGlyphs = true
		}
		if b.caretChunk.Valid() {
			b.sc.FreeChunk(b.caretChunk)
			b.caretChunk = 0
		}
		changed = true
	}
	b.selScratch = selPrims[:0]
	b.rectScratch = selBuf[:0]
	return needGlyphs, changed
}

func (b *TextBlock) syncSelectionOverlay(l *text.Layout, firstLine, lastLine int, hasBg, hasSel bool) (needGlyphs, changed bool) {
	selPrims := b.selScratch[:0]
	selBuf := b.rectScratch[:0]
	ox, oy := b.spec.OriginX, b.spec.OriginY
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
	return b.commitSelectionPrims(selPrims, selBuf)
}

func (b *TextBlock) syncDocSelectionOverlay(doc *text.DocLayout, y0, y1 float32, hasBg, hasSel bool) (needGlyphs, changed bool) {
	selPrims := b.selScratch[:0]
	selBuf := b.rectScratch[:0]
	ox, oy := b.spec.OriginX, b.spec.OriginY
	if hasBg {
		bgIdx := 0
		src := doc.Source()
		doc.ForEachVisibleLine(y0, y1, func(lineIdx int, paraIdx int, paraY float32, line *text.Line) bool {
			rStart, _ := src.ParagraphRuneRange(paraIdx)
			lineStart, lineEnd := rStart+line.Start, rStart+line.End
			for bgIdx < len(b.bgSpans) && b.bgSpans[bgIdx].End <= lineStart {
				bgIdx++
			}
			for bi := bgIdx; bi < len(b.bgSpans) && b.bgSpans[bi].Start < lineEnd; bi++ {
				sp := &b.bgSpans[bi]
				r0, r1 := max(sp.Start, lineStart), min(sp.End, lineEnd)
				if r1 <= r0 || (sp.Param == 0 && sp.InlineRGBA == 0) {
					continue
				}
				prevLen := len(selBuf)
				selBuf = doc.AppendLineRangeRects(selBuf, paraIdx, lineIdx, paraY, r0, r1)
				for ri := prevLen; ri < len(selBuf); ri++ {
					rect := selBuf[ri]
					if rect.Y+rect.H+sp.PadY <= y0 || rect.Y-sp.PadY >= y1 {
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
			return true
		})
	}
	if hasSel {
		selBuf = doc.AppendSelection(selBuf[:0], b.selStart, b.selEnd, y0, y1)
		for i := range selBuf {
			rect := selBuf[i]
			if rect.Y+rect.H <= y0 || rect.Y >= y1 {
				continue
			}
			selPrims = append(selPrims, scene.RectPrimitive(b.spec.Layer, rect.X+ox, rect.Y+oy, rect.W, rect.H, [4]float32{}, 0, b.spec.SelParam, 0))
		}
	}
	return b.commitSelectionPrims(selPrims, selBuf)
}

func (b *TextBlock) commitGlyphPrims(prims []scene.Primitive) (needOverlay bool) {
	ox, oy := b.spec.OriginX, b.spec.OriginY
	if ox != 0 || oy != 0 {
		for i := range prims {
			prims[i].Bounds[0] += ox
			prims[i].Bounds[1] += oy
			if prims[i].Kind == scene.PrimCurve {
				prims[i].Extra[0] += ox
				prims[i].Extra[1] += oy
			}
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
	b.primScratch = prims[:0]
	if b.surf != nil {
		if rt := b.surf.Runtime(); rt != nil && rt.AtlasPool != nil && rt.AtlasPool.Full() {
			b.chunkDirty = true
		}
	}
	return needOverlay
}

func (b *TextBlock) syncGlyphChunk(l *text.Layout, firstLine, lastLine int, scale float32) (needOverlay bool) {
	prims := b.primScratch[:0]
	if l != nil && len(l.Lines) > 0 {
		totalGlyphs := 0
		for li := firstLine; li < lastLine; li++ {
			totalGlyphs += len(l.Lines[li].Glyphs)
		}
		if cap(prims) < totalGlyphs {
			prims = slices.Grow(prims, totalGlyphs)
		}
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
				inlineRGBA := dec.InlineRGBA
				if param == 0 && inlineRGBA == 0 {
					param = b.spec.FgParam
					inlineRGBA = b.spec.InlineRGBA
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
						prims = b.sys.AppendDecorations(prims, l, li, runStart, k, b.spec.Layer, param, inlineRGBA, scale, dec.Kind, dec.Style)
						inSpan = false
					}
				}
				if inSpan {
					prims = b.sys.AppendDecorations(prims, l, li, runStart, len(line.Glyphs), b.spec.Layer, param, inlineRGBA, scale, dec.Kind, dec.Style)
				}
			}
		}
	}
	return b.commitGlyphPrims(prims)
}

func (b *TextBlock) emitDocBandPrims(doc *text.DocLayout, src *text.Source, paraIdx int, paraY float32, lines []text.Line, firstLine, lastLine int, scale float32) []scene.Primitive {
	prims := b.primScratch[:0]
	var runeOff int
	needRuneOff := len(b.fgSpans) > 0 || len(b.decs) > 0
	if needRuneOff && src != nil {
		runeOff, _ = src.ParagraphRuneRange(paraIdx)
	}
	decIdx := 0
	if len(b.decs) > 0 && firstLine < lastLine {
		firstStart := runeOff + lines[firstLine].Start
		decIdx = sort.Search(len(b.decs), func(i int) bool { return b.decs[i].End > firstStart })
	}
	for li := firstLine; li < lastLine; li++ {
		line := &lines[li]
		if b.spec.OutlineCurves && b.sc != nil {
			prims = b.appendOutlineLine(prims, line, runeOff, paraY, scale)
		} else if b.spec.JoinedRuns && b.spec.Opaque && len(line.Glyphs) > 1 {
			prims = b.appendJoinedLine(prims, line, runeOff, paraY, scale)
		} else {
			prims = doc.AppendLinePrimitives(prims, paraIdx, li, paraY, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, b.fgSpans, scale, b.spec.Shade, b.spec.Opaque)
		}
		if len(b.decs) == 0 {
			continue
		}
		lineStart, lineEnd := runeOff+line.Start, runeOff+line.End
		for decIdx < len(b.decs) && b.decs[decIdx].End <= lineStart {
			decIdx++
		}
		for di := decIdx; di < len(b.decs) && b.decs[di].Start < lineEnd; di++ {
			dec := &b.decs[di]
			r0, r1 := max(dec.Start, lineStart), min(dec.End, lineEnd)
			if r1 <= r0 {
				continue
			}
			param := dec.Param
			inlineRGBA := dec.InlineRGBA
			if param == 0 && inlineRGBA == 0 {
				param = b.spec.FgParam
				inlineRGBA = b.spec.InlineRGBA
			}
			inSpan := false
			runStart := 0
			for k := range line.Glyphs {
				gl := &line.Glyphs[k]
				c0 := runeOff + line.GlyphCluster(*gl)
				c1 := c0 + max(gl.Runes, 1)
				overlap := c0 < r1 && c1 > r0
				if overlap && !inSpan {
					runStart = k
					inSpan = true
				} else if !overlap && inSpan {
					prims = doc.AppendDecorations(prims, paraIdx, li, paraY, runStart, k, b.spec.Layer, param, inlineRGBA, scale, dec.Kind, dec.Style)
					inSpan = false
				}
			}
			if inSpan {
				prims = doc.AppendDecorations(prims, paraIdx, li, paraY, runStart, len(line.Glyphs), b.spec.Layer, param, inlineRGBA, scale, dec.Kind, dec.Style)
			}
		}
	}
	ox, oy := b.spec.OriginX, b.spec.OriginY
	if ox != 0 || oy != 0 {
		for i := range prims {
			prims[i].Bounds[0] += ox
			prims[i].Bounds[1] += oy
			if prims[i].Kind == scene.PrimCurve {
				prims[i].Extra[0] += ox
				prims[i].Extra[1] += oy
			}
		}
	}
	return prims
}

func (b *TextBlock) syncDocGlyphChunk(doc *text.DocLayout, y0, y1, scale float32) (needOverlay bool) {
	if b.chunk.Valid() {
		b.sc.FreeChunk(b.chunk)
		b.chunk = 0
	}
	forceAll := b.docChunksForceAll
	b.docChunksForceAll = false
	old := b.docChunks
	next := b.docChunksNext[:0]
	oldIdx := 0
	allocatedNew := false
	src := doc.Source()

	doc.ForEachVisibleParagraph(y0, y1, func(paraIdx int, paraY, _ float32) bool {
		lines := doc.ParagraphLines(paraIdx)
		if len(lines) == 0 {
			return true
		}
		visFirst := sort.Search(len(lines), func(i int) bool {
			return paraY+lines[i].Y+lines[i].Height > y0
		})
		visLast := sort.Search(len(lines), func(i int) bool {
			return paraY+lines[i].Y >= y1
		})
		if visFirst >= visLast {
			return true
		}
		paraGen := doc.ParagraphGen(paraIdx)

		emitBand := func(band, bandStart, bandEnd int) {
			for oldIdx < len(old) && (old[oldIdx].paraIdx < paraIdx || (old[oldIdx].paraIdx == paraIdx && old[oldIdx].band < band)) {
				if old[oldIdx].chunk.Valid() {
					b.sc.FreeChunk(old[oldIdx].chunk)
				}
				oldIdx++
			}
			var cur docChunkEntry
			if oldIdx < len(old) && old[oldIdx].paraIdx == paraIdx && old[oldIdx].band == band {
				cur = old[oldIdx]
				oldIdx++
				if !forceAll && cur.gen == paraGen && cur.paraY == paraY && cur.firstLine == bandStart && cur.lastLine == bandEnd && (cur.chunk.Valid() || cur.empty) {
					next = append(next, cur)
					return
				}
			}

			prims := b.emitDocBandPrims(doc, src, paraIdx, paraY, lines, bandStart, bandEnd, scale)
			if len(prims) == 0 {
				if cur.chunk.Valid() {
					b.sc.FreeChunk(cur.chunk)
					cur.chunk = 0
				}
				b.primScratch = prims[:0]
				next = append(next, docChunkEntry{
					paraIdx:   paraIdx,
					band:      band,
					gen:       paraGen,
					paraY:     paraY,
					firstLine: bandStart,
					lastLine:  bandEnd,
					empty:     true,
				})
				return
			}
			if !cur.chunk.Valid() || !b.sc.UpdateChunk(cur.chunk, prims) {
				cur.chunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, prims)
				allocatedNew = true
			}
			b.primScratch = prims[:0]
			next = append(next, docChunkEntry{
				paraIdx:   paraIdx,
				band:      band,
				chunk:     cur.chunk,
				gen:       paraGen,
				paraY:     paraY,
				firstLine: bandStart,
				lastLine:  bandEnd,
			})
		}

		if len(lines) <= docChunkBandLines {
			emitBand(0, visFirst, visLast)
			return true
		}
		for band := visFirst / docChunkBandLines; band*docChunkBandLines < visLast; band++ {
			bandStart := max(visFirst, band*docChunkBandLines)
			bandEnd := min(visLast, (band+1)*docChunkBandLines)
			emitBand(band, bandStart, bandEnd)
		}
		return true
	})

	for ; oldIdx < len(old); oldIdx++ {
		if old[oldIdx].chunk.Valid() {
			b.sc.FreeChunk(old[oldIdx].chunk)
		}
	}
	b.docChunks, b.docChunksNext = next, old[:0]
	b.docSynced = true
	if allocatedNew && b.caretChunk.Valid() {
		b.sc.FreeChunk(b.caretChunk)
		b.caretChunk = 0
		needOverlay = true
	}
	if b.surf != nil {
		if rt := b.surf.Runtime(); rt != nil && rt.AtlasPool != nil && rt.AtlasPool.Full() {
			b.chunkDirty = true
			b.docChunksForceAll = true
		}
	}
	return needOverlay
}

func (b *TextBlock) commitCaretSlice(caretSlice []scene.Primitive) bool {
	if len(caretSlice) == 0 {
		if b.caretChunk.Valid() {
			b.sc.FreeChunk(b.caretChunk)
			b.caretChunk = 0
			return true
		}
		return false
	}
	if !b.caretChunk.Valid() || !b.sc.UpdateChunk(b.caretChunk, caretSlice) {
		b.caretChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, caretSlice)
	}
	return true
}

func (b *TextBlock) syncCaretOverlay(l *text.Layout, hasCaret bool) bool {
	var caretSlice []scene.Primitive
	if hasCaret {
		cx, cy, ch := l.CaretAt(b.caret)
		if ch > 0 && (!b.hasClipWin || (cy+ch > b.clipY0 && cy < b.clipY1)) {
			w := b.caretWidth
			if w <= 0 {
				w = 1.5
			}
			b.caretPrims[0] = scene.RectPrimitive(b.spec.Layer, cx+b.spec.OriginX, cy+b.spec.OriginY, w, ch, [4]float32{}, 0, b.spec.CaretParam, 0)
			caretSlice = b.caretPrims[:1]
		}
	}
	return b.commitCaretSlice(caretSlice)
}

func (b *TextBlock) syncDocCaretOverlay(doc *text.DocLayout, y0, y1 float32, hasCaret bool) bool {
	var caretSlice []scene.Primitive
	if hasCaret {
		cx, cy, ch := doc.CaretAt(b.caret)
		if ch > 0 && cy+ch > y0 && cy < y1 {
			w := b.caretWidth
			if w <= 0 {
				w = 1.5
			}
			b.caretPrims[0] = scene.RectPrimitive(b.spec.Layer, cx+b.spec.OriginX, cy+b.spec.OriginY, w, ch, [4]float32{}, 0, b.spec.CaretParam, 0)
			caretSlice = b.caretPrims[:1]
		}
	}
	return b.commitCaretSlice(caretSlice)
}

type glyphCurveKey struct {
	font *text.Font
	id   uint32
}

type glyphCurveEntry struct {
	shapeID uint16
	bbox    [4]float32
	valid   bool
}

func (b *TextBlock) internGlyphCurve(f *text.Font, id uint32) (uint16, [4]float32, bool) {
	if b == nil || b.sc == nil || f == nil || f.Color() {
		return 0, [4]float32{}, false
	}
	curves := b.sc.Curves()
	if curves == nil {
		return 0, [4]float32{}, false
	}
	if ep := curves.CompactEpoch(); b.glyphCurvesEpoch != ep {
		clear(b.glyphCurves)
		b.glyphCurvesEpoch = ep
	}
	if b.glyphCurves == nil {
		b.glyphCurves = make(map[glyphCurveKey]glyphCurveEntry, 256)
	}
	key := glyphCurveKey{font: f, id: id}
	if e, ok := b.glyphCurves[key]; ok {
		return e.shapeID, e.bbox, e.valid
	}
	segs := text.GlyphPath(f, id)
	if len(segs) == 0 {
		b.glyphCurves[key] = glyphCurveEntry{valid: false}
		return 0, [4]float32{}, false
	}
	shapeID, bbox, ok := curves.Intern(0, true, func(cb *scene.CurveBuilder) {
		for i := range segs {
			seg := segs[i]
			switch seg.Op {
			case text.PathMove:
				cb.MoveTo(seg.Pts[0][0], -seg.Pts[0][1])
			case text.PathLine:
				cb.LineTo(seg.Pts[0][0], -seg.Pts[0][1])
			case text.PathQuad:
				cb.QuadTo(seg.Pts[0][0], -seg.Pts[0][1], seg.Pts[1][0], -seg.Pts[1][1])
			case text.PathCubic:
				cb.CubicTo(seg.Pts[0][0], -seg.Pts[0][1], seg.Pts[1][0], -seg.Pts[1][1], seg.Pts[2][0], -seg.Pts[2][1])
			case text.PathClose:
				cb.Close()
			}
		}
	})
	e := glyphCurveEntry{shapeID: shapeID, bbox: bbox, valid: ok}
	b.glyphCurves[key] = e
	return e.shapeID, e.bbox, e.valid
}

func (b *TextBlock) appendLine(dst []scene.Primitive, l *text.Layout, li int, scale float32) []scene.Primitive {
	if b.spec.OutlineCurves && b.sc != nil {
		return b.appendOutlineLine(dst, &l.Lines[li], 0, 0, scale)
	}
	if !b.spec.JoinedRuns || !b.spec.Opaque || len(l.Lines[li].Glyphs) <= 1 {
		if len(b.fgSpans) == 0 {
			return b.sys.AppendLinePrimitives(dst, l, li, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, scale, b.spec.Shade, b.spec.Opaque)
		}
		return b.sys.AppendLinePrimitivesSpanned(dst, l, li, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, b.fgSpans, scale, b.spec.Shade, b.spec.Opaque)
	}
	return b.appendJoinedLine(dst, &l.Lines[li], 0, 0, scale)
}

func (b *TextBlock) appendOutlineLine(dst []scene.Primitive, line *text.Line, runeOff int, yOff, scale float32) []scene.Primitive {
	var lineSpans []text.ColorSpan
	if len(b.fgSpans) > 0 {
		lineEnd := runeOff + line.End
		hi := sort.Search(len(b.fgSpans), func(i int) bool { return b.fgSpans[i].Start >= lineEnd })
		lineSpans = b.fgSpans[:hi]
	}
	spanCur := 0
	invScale := 1 / max(scale, float32(1))
	for k := range line.Glyphs {
		gl := &line.Glyphs[k]
		if gl.Font == nil || gl.Object {
			continue
		}
		gp, gc := b.spec.FgParam, b.spec.InlineRGBA
		if len(lineSpans) > 0 {
			gp, gc = text.ResolveColorAt(lineSpans, runeOff+line.GlyphCluster(*gl), b.spec.FgParam, b.spec.InlineRGBA, &spanCur)
		}
		gx := gl.X
		gy := line.GlyphY(*gl) + yOff
		if !gl.Font.Color() {
			if shapeID, bbox, ok := b.internGlyphCurve(gl.Font, gl.ID); ok {
				bw := bbox[2] - bbox[0]
				bh := bbox[3] - bbox[1]
				if bw <= 0 || bh <= 0 {
					continue
				}
				gScale := float32(1)
				invGScale := float32(1)
				if gl.Size > 0 && gl.Font.Size > 0 && abs32(gl.Size-gl.Font.Size) > 1e-3 {
					gScale = gl.Size / gl.Font.Size
					invGScale = 1 / gScale
				}
				var flags scene.PrimitiveFlags
				if gp == 0 {
					flags = scene.PrimFlagInlineColor
				}
				pr := scene.CurvePrimitive(
					b.spec.Layer,
					shapeID,
					scene.CurveFillNonZero,
					[4]float32{gx + bbox[0]*gScale, gy + bbox[1]*gScale, bw * gScale, bh * gScale},
					[4]float32{invGScale, 0, 0, invGScale},
					gx, gy, 0, gScale,
					flags, gp, gc,
				)
				dst = append(dst, pr)
				continue
			}
		}
		img := b.sys.GlyphRetained(gl.Font, gl.ID, scale, b.spec.Shade, b.spec.Opaque)
		if !img.OK || img.W <= 0 || img.H <= 0 {
			continue
		}
		flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
		if gp == 0 {
			flags |= scene.PrimFlagInlineColor
		}
		pr := scene.GlyphPrimitive(
			b.spec.Layer, img.AtlasKind(), img.Page,
			gx+img.Left*invScale, gy+img.Top*invScale,
			float32(img.W)*invScale, float32(img.H)*invScale,
			float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
			flags, gp,
		)
		pr.InlineColor = gc
		dst = append(dst, pr)
	}
	return dst
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func (b *TextBlock) appendJoinedLine(dst []scene.Primitive, line *text.Line, runeOff int, yOff float32, scale float32) []scene.Primitive {
	invScale := 1 / scale
	var lineSpans []text.ColorSpan
	if len(b.fgSpans) > 0 {
		lineEnd := runeOff + line.End
		hi := sort.Search(len(b.fgSpans), func(i int) bool { return b.fgSpans[i].Start >= lineEnd })
		lineSpans = b.fgSpans[:hi]
	}
	spanCur := 0
	var ids [64]uint32
	var xs [64]float32
	for i := 0; i < len(line.Glyphs); {
		f := line.Glyphs[i].Font
		baseY := line.GlyphY(line.Glyphs[i]) + yOff
		runParam, runRGBA := text.ResolveColorAt(lineSpans, runeOff+line.GlyphCluster(line.Glyphs[i]), b.spec.FgParam, b.spec.InlineRGBA, &spanCur)
		j := i + 1
		for j < len(line.Glyphs) &&
			line.Glyphs[j].Font == f &&
			line.GlyphY(line.Glyphs[j])+yOff == baseY &&
			line.Glyphs[j].Advance > 0 &&
			!line.Glyphs[j].Object &&
			j-i < 64 {
			if len(lineSpans) > 0 {
				np, nc := text.ResolveColorAt(lineSpans, runeOff+line.GlyphCluster(line.Glyphs[j]), b.spec.FgParam, b.spec.InlineRGBA, &spanCur)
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
			gy := line.GlyphY(*gl) + yOff + img.Top*invScale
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

// SyncIME pushes the caret geometry and selection snapshot to Surface.SetTextInput.
// layerOriginX and layerOriginY specify the block's parent layer origin in surface DIPs.
func (b *TextBlock) SyncIME(layerOriginX, layerOriginY float64, purpose sysinput.TextInputPurpose, active bool) {
	b.SyncIMEWithOptions(layerOriginX, layerOriginY, purpose, active, nil, false)
}

// SyncIMEWithOptions pushes the caret geometry, selection snapshot, and optional custom
// TextInputClient / NoInputMethod flag to Surface.SetTextInput.
// layerOriginX and layerOriginY specify the block's parent layer origin in surface DIPs.
func (b *TextBlock) SyncIMEWithOptions(layerOriginX, layerOriginY float64, purpose sysinput.TextInputPurpose, active bool, client sysinput.TextInputClient, noInputMethod bool) {
	if b == nil || b.surf == nil {
		return
	}
	if !active {
		b.surf.SetTextInput(sysinput.TextInputState{Active: false})
		return
	}
	var cx, cy, ch float32
	var imeText string
	var selS, selE int
	if b.useDocLayout() {
		doc := b.ensureDocLayout()
		src := doc.Source()
		runeLen := src.RuneLen()
		caretClamped := max(0, min(b.caret.Index, runeLen))
		cx, cy, ch = doc.CaretAt(text.CaretPosition{Index: caretClamped, Affinity: b.caret.Affinity})
		paraIdx := src.ParagraphAtRune(caretClamped)
		rStart, rEnd := src.ParagraphRuneRange(paraIdx)
		paraRuneLen := rEnd - rStart
		imeText = src.Paragraph(paraIdx)
		localCaret := max(0, min(caretClamped-rStart, paraRuneLen))
		selS = max(0, min(min(b.selStart, b.selEnd)-rStart, paraRuneLen))
		selE = max(0, min(max(b.selStart, b.selEnd)-rStart, paraRuneLen))
		if selS == selE {
			selS, selE = localCaret, localCaret
		}
	} else {
		l := b.Layout()
		var runeLen int
		if l != nil {
			runeLen = len(l.Runes)
			cx, cy, ch = l.CaretAt(b.caret)
		} else {
			runeLen = utf8.RuneCountInString(b.spec.Params.Text)
		}
		imeText = b.spec.Params.Text
		caretClamped := max(0, min(b.caret.Index, runeLen))
		selS = max(0, min(min(b.selStart, b.selEnd), runeLen))
		selE = max(0, min(max(b.selStart, b.selEnd), runeLen))
		if selS == selE {
			selS, selE = caretClamped, caretClamped
		}
	}
	if ch <= 0 {
		ch = b.spec.Params.Style.FontSize()
	}
	w := b.caretWidth
	if w <= 0 {
		w = 1
	}
	b.surf.SetTextInput(sysinput.TextInputState{
		Active:  true,
		Purpose: purpose,
		Caret: geom.RectF{
			X: layerOriginX + float64(b.spec.OriginX) + float64(cx),
			Y: layerOriginY + float64(b.spec.OriginY) + float64(cy),
			W: float64(w),
			H: float64(ch),
		},
		Text:          imeText,
		Start:         selS,
		End:           selE,
		Client:        client,
		NoInputMethod: noInputMethod,
	})
}
