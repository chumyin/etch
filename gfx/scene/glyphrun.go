package scene

import "math"

const maxGlyphRunDeltaDIP = float32(2000.0)

// GlyphPosInput describes one shaped glyph in block-local DIPs prior to chunking.
type GlyphPosInput struct {
	X, Y             float32
	MetricIdx, Flags uint16
	LineIdx          uint32
}

// EmitGlyphRunChunks packs glyphs into chunked KindGlyphRun Items, CullBounds, and 8B GlyphInsts.
// Item.Geom stores {anchorX, anchorY, float32(glyphStart), float32(chunkLen)}; Item.Param stores
// {bitcast(glyphStart), float32(chunkLen), 1.0, 0}. Splits at MaxGlyphsPerRun (16), on LineIdx
// change, or before |dx|/|dy| from the chunk anchor exceeds 2000 DIPs (int16 12.4 safety).
func EmitGlyphRunChunks(sc *GPUScene, glyphs []GlyphPosInput, originX, originY float32, color [4]float32,
	paramID ParamID, xfIdx uint16, clipIdx int32, spanID, psoBucket uint32) (itemCount uint32) {
	if sc == nil || len(glyphs) == 0 {
		return 0
	}
	for i := 0; i < len(glyphs); {
		ax, ay, line := originX+glyphs[i].X, originY+glyphs[i].Y, glyphs[i].LineIdx
		glyphStart := uint32(len(sc.Glyphs))
		var chunkFlags ItemFlags
		minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
		maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
		chunkLen := 0
		for i < len(glyphs) && chunkLen < MaxGlyphsPerRun {
			g := glyphs[i]
			gx, gy := originX+g.X, originY+g.Y
			dx, dy := gx-ax, gy-ay
			if chunkLen > 0 && (g.LineIdx != line || dx > maxGlyphRunDeltaDIP || dx < -maxGlyphRunDeltaDIP || dy > maxGlyphRunDeltaDIP || dy < -maxGlyphRunDeltaDIP) {
				break
			}
			sc.Glyphs = append(sc.Glyphs, GlyphInst{
				DXQ4: int16(math.Round(float64(dx) * 16.0)), DYQ4: int16(math.Round(float64(dy) * 16.0)),
				MetricIdx: g.MetricIdx, Flags: g.Flags,
			})
			chunkFlags |= ItemFlags(g.Flags) &^ (FlagOpaqueRect | FlagColorEmoji)
			var gw, gh float32
			if int(g.MetricIdx) < len(sc.GlyphMetrics) {
				gw, gh = max(sc.GlyphMetrics[g.MetricIdx].W, 0), max(sc.GlyphMetrics[g.MetricIdx].H, 0)
			}
			minX, minY, maxX, maxY = min(minX, gx), min(minY, gy), max(maxX, gx+gw), max(maxY, gy+gh)
			chunkLen++
			i++
		}
		sc.Items = append(sc.Items, Item{
			Geom: [4]float32{ax, ay, float32(glyphStart), float32(chunkLen)}, Color0: color,
			Param: [4]float32{math.Float32frombits(glyphStart), float32(chunkLen), 1.0, 0},
			Kind:  PackItemKind(KindGlyphRun, paramID, 0), ClipIdx: clipIdx, XFFlags: PackXFFlags(xfIdx, chunkFlags),
		})
		sc.Bounds = append(sc.Bounds, CullBounds{
			LX0: minX - SlugEarlyBreakPad, LY0: minY - SlugEarlyBreakPad,
			LX1: maxX + SlugEarlyBreakPad, LY1: maxY + SlugEarlyBreakPad,
			XFFlags: PackXFFlags(xfIdx, chunkFlags), GlyphCount: uint32(chunkLen), SpanID: spanID, PSOBucket: psoBucket,
		})
		itemCount++
	}
	return itemCount
}
