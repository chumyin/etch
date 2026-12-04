package canvas

import "github.com/ekesti/etch/gfx/scene"

func BaseChunkForTest(c *Canvas) scene.ChunkID { return c.chunk }
func OverChunkForTest(c *Canvas) scene.ChunkID { return c.overID }
func PrimCountForTest(c *Canvas) int           { return len(c.prims) }

func HashPathForTest(cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) uint64 {
	return hashPath(cmds, isStroke, strokeWidth, rule, scale)
}

func PathCacheHasKeyForTest(c *PathCache, key uint64) bool {
	_, ok := c.byKey[key]
	return ok
}

func PathCacheRasterizeForTest(c *PathCache, cmds []PathCmd, isStroke bool, strokeWidth float32, rule FillRule, scale float32) ([2]float32, int, int, []byte) {
	return c.rasterize(cmds, isStroke, strokeWidth, rule, scale)
}

func TextBlockSelChunkForTest(tb *TextBlock) scene.ChunkID   { return tb.selChunk }
func TextBlockCaretChunkForTest(tb *TextBlock) scene.ChunkID { return tb.caretChunk }
func TextBlockLayoutDirtyForTest(tb *TextBlock) bool         { return tb.layoutDirty }
