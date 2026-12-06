package paint

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
)

// RecorderOptions configures headless vector capture in Recorder.
type RecorderOptions struct {
	// OutlineGlyphs expands each shaped glyph in Text() calls into vector PathCmd
	// outlines via text.GlyphPath during the same single capture pass (for PDF/SVG export).
	OutlineGlyphs bool
}

// OpKind identifies the operation type stored in a RecordOp.
type OpKind uint8

const (
	OpFillRect OpKind = iota
	OpBorder
	OpShadow
	OpFillPath
	OpStrokePath
	OpImage
	OpExternalTexture
	OpText
	OpGlyphOutline
	OpOverlayFill
)

// RecordOp represents one captured vector drawing command with fully resolved
// transform, clip, and cumulative opacity state.
type RecordOp struct {
	Kind        OpKind
	State       DrawState
	Rect        geom.RectF
	Radii       [4]float32
	Color       Color
	Brush       Brush
	HasBrush    bool
	Border      BorderStyle
	Shadow      ShadowStyle
	StrokeWidth float32
	FillRule    FillRule
	PathStart   int
	PathLen     int
	Image         gpu.ImageHandle
	Texture       gpu.TextureHandle
	FilterNearest bool
	UV            geom.RectF
	TextPos        PtF
	TextLayout     *text.Layout
	TextColorSpans []TextColorSpan
	GlyphID        uint32
	GlyphFont      *text.Font
}

// Recorder is a headless vector Sink capturing drawing calls (and optional glyph
// vector curves) in a single pass with zero rt/engine, GPU, or UI dependencies.
type Recorder struct {
	opts       RecorderOptions
	ops        []RecordOp
	pathData   []PathCmd
	outlineCnt int
}

var (
	_ Sink                = (*Recorder)(nil)
	_ ExternalTextureSink = (*Recorder)(nil)
)

// NewRecorder constructs a headless vector Recorder.
func NewRecorder(opts RecorderOptions) *Recorder {
	return &Recorder{
		opts: opts,
		ops:  make([]RecordOp, 0, 32),
	}
}

// Reset clears captured ops and path storage while preserving slice capacities.
func (r *Recorder) Reset() {
	if r == nil {
		return
	}
	clear(r.ops)
	r.ops = r.ops[:0]
	r.pathData = r.pathData[:0]
	r.outlineCnt = 0
}

// Ops returns the captured drawing operations in submission order.
func (r *Recorder) Ops() []RecordOp {
	if r == nil {
		return nil
	}
	return r.ops
}

// OpPath returns the path commands belonging to op (empty if op has no path).
func (r *Recorder) OpPath(op RecordOp) []PathCmd {
	if r == nil || op.PathLen <= 0 || op.PathStart < 0 || op.PathStart+op.PathLen > len(r.pathData) {
		return nil
	}
	return r.pathData[op.PathStart : op.PathStart+op.PathLen]
}

// GlyphOutlineCount returns the number of OpGlyphOutline records captured since Reset.
func (r *Recorder) GlyphOutlineCount() int {
	if r == nil {
		return 0
	}
	return r.outlineCnt
}

func (r *Recorder) FillRect(st *DrawState, rect geom.RectF, radii [4]float32, color Color) {
	r.ops = append(r.ops, RecordOp{
		Kind:  OpFillRect,
		State: *st,
		Rect:  rect,
		Radii: radii,
		Color: color.MulAlpha(st.Opacity),
	})
}

func (r *Recorder) Border(st *DrawState, rect geom.RectF, style BorderStyle) {
	style.Color = style.Color.MulAlpha(st.Opacity)
	r.ops = append(r.ops, RecordOp{
		Kind:   OpBorder,
		State:  *st,
		Rect:   rect,
		Radii:  style.Radii,
		Color:  style.Color,
		Border: style,
	})
}

func (r *Recorder) Shadow(st *DrawState, rect geom.RectF, style ShadowStyle) {
	style.Color = style.Color.MulAlpha(st.Opacity)
	r.ops = append(r.ops, RecordOp{
		Kind:   OpShadow,
		State:  *st,
		Rect:   rect,
		Radii:  style.Radii,
		Color:  style.Color,
		Shadow: style,
	})
}

func (r *Recorder) FillPath(st *DrawState, cmds []PathCmd, rule FillRule, color Color) {
	start := len(r.pathData)
	r.pathData = append(r.pathData, cmds...)
	r.ops = append(r.ops, RecordOp{
		Kind:      OpFillPath,
		State:     *st,
		Color:     color.MulAlpha(st.Opacity),
		FillRule:  rule,
		PathStart: start,
		PathLen:   len(cmds),
	})
}

func (r *Recorder) StrokePath(st *DrawState, cmds []PathCmd, width float32, color Color) {
	start := len(r.pathData)
	r.pathData = append(r.pathData, cmds...)
	r.ops = append(r.ops, RecordOp{
		Kind:        OpStrokePath,
		State:       *st,
		Color:       color.MulAlpha(st.Opacity),
		StrokeWidth: width,
		PathStart:   start,
		PathLen:     len(cmds),
	})
}

func cloneBrushScaled(b Brush, opacity float32) Brush {
	b.Color = b.Color.MulAlpha(opacity)
	if len(b.Stops) > 0 {
		stops := make([]GradientStop, len(b.Stops))
		for i, s := range b.Stops {
			s.Color = s.Color.MulAlpha(opacity)
			stops[i] = s
		}
		b.Stops = stops
	}
	return b
}

func (r *Recorder) FillPathBrush(st *DrawState, cmds []PathCmd, _ uint64, rule FillRule, brush Brush) {
	start := len(r.pathData)
	r.pathData = append(r.pathData, cmds...)
	scaled := cloneBrushScaled(brush, st.Opacity)
	col := scaled.Color
	if scaled.Kind != BrushSolid && len(scaled.Stops) > 0 {
		col = scaled.Stops[0].Color
	}
	r.ops = append(r.ops, RecordOp{
		Kind:      OpFillPath,
		State:     *st,
		Color:     col,
		Brush:     scaled,
		HasBrush:  true,
		FillRule:  rule,
		PathStart: start,
		PathLen:   len(cmds),
	})
}

func (r *Recorder) StrokePathBrush(st *DrawState, cmds []PathCmd, _ uint64, width float32, brush Brush) {
	start := len(r.pathData)
	r.pathData = append(r.pathData, cmds...)
	scaled := cloneBrushScaled(brush, st.Opacity)
	col := scaled.Color
	if scaled.Kind != BrushSolid && len(scaled.Stops) > 0 {
		col = scaled.Stops[0].Color
	}
	r.ops = append(r.ops, RecordOp{
		Kind:        OpStrokePath,
		State:       *st,
		Color:       col,
		Brush:       scaled,
		HasBrush:    true,
		StrokeWidth: width,
		PathStart:   start,
		PathLen:     len(cmds),
	})
}

func (r *Recorder) Image(st *DrawState, rect geom.RectF, radii [4]float32, img gpu.ImageHandle, uv geom.RectF, tint Color) {
	r.ops = append(r.ops, RecordOp{
		Kind:  OpImage,
		State: *st,
		Rect:  rect,
		Radii: radii,
		Image: img,
		UV:    uv,
		Color: tint.MulAlpha(st.Opacity),
	})
}

func (r *Recorder) ExternalTexture(st *DrawState, rect geom.RectF, radii [4]float32, tex gpu.TextureHandle, uv geom.RectF, tint Color, filterNearest bool) {
	r.ops = append(r.ops, RecordOp{
		Kind:          OpExternalTexture,
		State:         *st,
		Rect:          rect,
		Radii:         radii,
		Texture:       tex,
		FilterNearest: filterNearest,
		UV:            uv,
		Color:         tint.MulAlpha(st.Opacity),
	})
}

func (r *Recorder) Text(st *DrawState, pos PtF, layout *text.Layout, color Color) {
	r.recordText(st, pos, layout, color, nil)
}

func (r *Recorder) TextColored(st *DrawState, pos PtF, layout *text.Layout, color Color, spans []TextColorSpan) {
	r.recordText(st, pos, layout, color, spans)
}

func (r *Recorder) recordText(st *DrawState, pos PtF, layout *text.Layout, color Color, spans []TextColorSpan) {
	effColor := color.MulAlpha(st.Opacity)
	var copied []TextColorSpan
	if len(spans) > 0 {
		copied = make([]TextColorSpan, len(spans))
		for i, sp := range spans {
			sp.Color = sp.Color.MulAlpha(st.Opacity)
			copied[i] = sp
		}
	}
	r.ops = append(r.ops, RecordOp{
		Kind:           OpText,
		State:          *st,
		TextPos:        pos,
		TextLayout:     layout,
		TextColorSpans: copied,
		Color:          effColor,
	})
	if !r.opts.OutlineGlyphs || layout == nil {
		return
	}
	for li := range layout.Lines {
		line := &layout.Lines[li]
		glyphs := line.Glyphs
		for gi := range glyphs {
			g := &glyphs[gi]
			if g.Object || g.Font == nil {
				continue
			}
			segs := text.GlyphPath(g.Font, g.ID)
			if len(segs) == 0 {
				continue
			}
			glyphColor := effColor
			if len(copied) > 0 {
				cluster := line.GlyphCluster(*g)
				for _, sp := range copied {
					if cluster >= sp.Start && cluster < sp.End {
						glyphColor = sp.Color
						break
					}
					if sp.Start > cluster {
						break
					}
				}
			}
			gy := pos.Y + line.GlyphY(*g)
			start := len(r.pathData)
			r.pathData = AppendGlyphSegs(r.pathData, segs, pos.X+g.X, gy)
			added := len(r.pathData) - start
			if added == 0 {
				continue
			}
			r.ops = append(r.ops, RecordOp{
				Kind:      OpGlyphOutline,
				State:     *st,
				Color:     glyphColor,
				FillRule:  FillNonZero,
				PathStart: start,
				PathLen:   added,
				TextPos:   PtF{X: pos.X + g.X, Y: gy},
				GlyphID:   g.ID,
				GlyphFont: g.Font,
			})
			r.outlineCnt++
		}
	}
}

func (r *Recorder) OverlayFill(st *DrawState, rect geom.RectF, radii [4]float32, color Color) {
	r.ops = append(r.ops, RecordOp{
		Kind:  OpOverlayFill,
		State: *st,
		Rect:  rect,
		Radii: radii,
		Color: color.MulAlpha(st.Opacity),
	})
}
