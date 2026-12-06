package paint

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
)

// Sink consumes resolved drawing operations emitted by a Painter.
//
// Implementations include rt/engine.CanvasSink (GPU/software surface output) and
// paint.Recorder (headless 1-pass vector capture for PDF/SVG/print export).
type Sink interface {
	FillRect(st *DrawState, r geom.RectF, radii [4]float32, color Color)
	Border(st *DrawState, r geom.RectF, style BorderStyle)
	Shadow(st *DrawState, r geom.RectF, style ShadowStyle)
	FillPath(st *DrawState, cmds []PathCmd, rule FillRule, color Color)
	StrokePath(st *DrawState, cmds []PathCmd, width float32, color Color)
	FillPathBrush(st *DrawState, cmds []PathCmd, hash uint64, rule FillRule, brush Brush)
	StrokePathBrush(st *DrawState, cmds []PathCmd, hash uint64, width float32, brush Brush)
	Image(st *DrawState, r geom.RectF, radii [4]float32, img gpu.ImageHandle, uv geom.RectF, tint Color)
	Text(st *DrawState, pos PtF, layout *text.Layout, color Color)
	TextColored(st *DrawState, pos PtF, layout *text.Layout, color Color, spans []TextColorSpan)
	OverlayFill(st *DrawState, r geom.RectF, radii [4]float32, color Color)
}

// ExternalTextureSink is an optional Sink extension implemented by sinks that
// support drawing ExternalTexture handles (GPU-native textures / offscreen targets).
type ExternalTextureSink interface {
	ExternalTexture(st *DrawState, r geom.RectF, radii [4]float32, tex gpu.TextureHandle, uv geom.RectF, tint Color, filterNearest bool)
}
