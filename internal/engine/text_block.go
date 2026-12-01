package engine

import (
	"math"
	"sort"
	"unicode/utf8"

	"github.com/ekesti/etch/internal/content"
	"github.com/ekesti/etch/internal/platform"
	"github.com/ekesti/etch/internal/scene"
	"github.com/ekesti/etch/internal/text"
)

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

	prims           []scene.Primitive
	selPrims        []scene.Primitive
	caretPrims      [1]scene.Primitive
	selBuf          []text.Rect
	decs            []TextDecorationSpan
	selStart        int
	selEnd          int
	caretRune       int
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
		prims:        make([]scene.Primitive, 0, 64),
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

// SetSelection updates [start, end) selection runes, caret rune index, and visibility
// without triggering relayout or re-emitting retained glyph primitives.
func (b *TextBlock) SetSelection(selStart, selEnd, caretRune int, showCaret bool) {
	if selStart > selEnd {
		selStart, selEnd = selEnd, selStart
	}
	if b.selStart == selStart && b.selEnd == selEnd && b.caretRune == caretRune && b.caretShow == showCaret {
		return
	}
	b.selStart = selStart
	b.selEnd = selEnd
	b.caretRune = caretRune
	b.caretShow = showCaret
	b.overlayDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
}

// SetDecorations replaces decoration spans for b.
func (b *TextBlock) SetDecorations(decs []TextDecorationSpan) {
	b.decs = append(b.decs[:0], decs...)
	b.chunkDirty = true
	if b.surf != nil {
		b.surf.MarkDirty(content.DirtyPaint)
	}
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
	b.layout = b.sys.Layout(b.spec.Params)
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
	needGlyphs := b.chunkDirty || !b.chunk.Valid()
	needOverlay := b.overlayDirty || !b.selChunk.Valid() || !b.caretChunk.Valid()
	if !needGlyphs && !needOverlay {
		return false
	}
	b.chunkDirty = false
	b.overlayDirty = false
	b.lastScale = scale
	b.lastRepackEpoch = repackEpoch

	l := b.layout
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

	changed := false
	// Maintain strict allocation order at b.spec.ZOrder: selChunk -> chunk -> caretChunk.
	if needOverlay {
		b.selPrims = b.selPrims[:0]
		if l != nil && len(l.Lines) > 0 && b.spec.SelParam != 0 && b.selEnd > b.selStart {
			b.selBuf = l.AppendSelection(b.selBuf[:0], b.selStart, b.selEnd, false)
			for i := range b.selBuf {
				rect := b.selBuf[i]
				if b.hasClipWin && (rect.Y+rect.H <= b.clipY0 || rect.Y >= b.clipY1) {
					continue
				}
				b.selPrims = append(b.selPrims, scene.RectPrimitive(b.spec.Layer, rect.X, rect.Y, rect.W, rect.H, [4]float32{}, 0, b.spec.SelParam, 0))
			}
		}
		if b.selChunk == 0 || !b.sc.UpdateChunk(b.selChunk, b.selPrims) {
			b.selChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, b.selPrims)
		}
		changed = true
	}

	if needGlyphs {
		b.prims = b.prims[:0]
		if l != nil && len(l.Lines) > 0 {
			for li := firstLine; li < lastLine; li++ {
				b.prims = b.appendLine(b.prims, l, li, scale)
				line := &l.Lines[li]
				for di := range b.decs {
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
						c0 := gl.Cluster
						c1 := c0 + max(gl.Runes, 1)
						overlap := c0 < r1 && c1 > r0
						if overlap && !inSpan {
							runStart = k
							inSpan = true
						} else if !overlap && inSpan {
							b.prims = b.sys.AppendDecorations(b.prims, l, li, runStart, k, b.spec.Layer, param, b.spec.InlineRGBA, scale, dec.Kind, dec.Style)
							inSpan = false
						}
					}
					if inSpan {
						b.prims = b.sys.AppendDecorations(b.prims, l, li, runStart, len(line.Glyphs), b.spec.Layer, param, b.spec.InlineRGBA, scale, dec.Kind, dec.Style)
					}
				}
			}
		}
		if b.chunk == 0 || !b.sc.UpdateChunk(b.chunk, b.prims) {
			b.chunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, b.prims)
		}
		if b.surf != nil && b.surf.rt != nil && b.surf.rt.AtlasPool != nil && b.surf.rt.AtlasPool.Full() {
			b.chunkDirty = true
		}
		changed = true
	}

	if needOverlay {
		var caretSlice []scene.Primitive
		if l != nil && b.caretShow && b.spec.CaretParam != 0 {
			cx, cy, ch := l.Caret(b.caretRune)
			if ch > 0 && (!b.hasClipWin || (cy+ch > b.clipY0 && cy < b.clipY1)) {
				w := b.caretWidth
				if w <= 0 {
					w = 1.5
				}
				b.caretPrims[0] = scene.RectPrimitive(b.spec.Layer, cx, cy, w, ch, [4]float32{}, 0, b.spec.CaretParam, 0)
				caretSlice = b.caretPrims[:1]
			}
		}
		if b.caretChunk == 0 || !b.sc.UpdateChunk(b.caretChunk, caretSlice) {
			b.caretChunk = b.sc.AllocChunk(b.spec.Layer, b.spec.ZOrder, caretSlice)
		}
		changed = true
	}

	return changed
}

func (b *TextBlock) appendLine(dst []scene.Primitive, l *text.Layout, li int, scale float32) []scene.Primitive {
	if !b.spec.JoinedRuns || !b.spec.Opaque || len(l.Lines[li].Glyphs) <= 1 {
		return b.sys.AppendLinePrimitives(dst, l, li, b.spec.Layer, b.spec.FgParam, b.spec.InlineRGBA, scale, b.spec.Shade, b.spec.Opaque)
	}
	invScale := 1 / scale
	line := &l.Lines[li]
	var ids [64]uint32
	var xs [64]float32
	for i := 0; i < len(line.Glyphs); {
		f := line.Glyphs[i].Font
		baseY := line.Glyphs[i].Y
		j := i + 1
		for j < len(line.Glyphs) &&
			line.Glyphs[j].Font == f &&
			line.Glyphs[j].Y == baseY &&
			line.Glyphs[j].Advance > 0 &&
			!line.Glyphs[j].Object &&
			j-i < 64 {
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
				if b.spec.FgParam == 0 {
					flags |= scene.PrimFlagInlineColor
				}
				gx := line.Glyphs[i].X + img.Left*invScale
				gy := line.Glyphs[i].Y + img.Top*invScale
				gw := float32(img.W) * invScale
				gh := float32(img.H) * invScale
				pr := scene.GlyphPrimitive(
					b.spec.Layer, img.AtlasKind(), img.Page,
					gx, gy, gw, gh,
					float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
					flags, b.spec.FgParam,
				)
				pr.InlineColor = b.spec.InlineRGBA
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
			flags := img.PrimitiveFlags() | scene.PrimFlagSnapText
			if b.spec.FgParam == 0 {
				flags |= scene.PrimFlagInlineColor
			}
			gx := gl.X + img.Left*invScale
			gy := gl.Y + img.Top*invScale
			pr := scene.GlyphPrimitive(
				b.spec.Layer, img.AtlasKind(), img.Page,
				gx, gy, float32(img.W)*invScale, float32(img.H)*invScale,
				float32(img.X), float32(img.Y), float32(img.W), float32(img.H),
				flags, b.spec.FgParam,
			)
			pr.InlineColor = b.spec.InlineRGBA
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

// SyncIME pushes the caret geometry and selection snapshot to Surface.Conn().Surface.SetTextInput.
func (b *TextBlock) SyncIME(originX, originY float64, purpose platform.TextInputPurpose, active bool) {
	if b == nil || b.surf == nil || b.surf.conn == nil || b.surf.conn.Surface == nil {
		return
	}
	if !active {
		b.surf.conn.Surface.SetTextInput(platform.TextInputState{Active: false})
		return
	}
	l := b.Layout()
	var cx, cy, ch float32
	var runeLen int
	if l != nil {
		runeLen = len(l.Runes)
		cx, cy, ch = l.Caret(b.caretRune)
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
	caretClamped := max(0, min(b.caretRune, runeLen))
	selS := max(0, min(min(b.selStart, b.selEnd), runeLen))
	selE := max(0, min(max(b.selStart, b.selEnd), runeLen))
	if selS == selE {
		selS, selE = caretClamped, caretClamped
	}
	b.surf.conn.Surface.SetTextInput(platform.TextInputState{
		Active:  true,
		Purpose: purpose,
		Caret: platform.RectF{
			X: originX + float64(cx),
			Y: originY + float64(cy),
			W: float64(w),
			H: float64(ch),
		},
		Text:  b.spec.Params.Text,
		Start: selS,
		End:   selE,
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
