package paint

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/text"
)

const painterInlineDepth = 8

// Painter is a stateful, push/pop 2D vector drawing frontend writing into any Sink.
//
// Stacks up to depth 8 live inline inside the struct and Reset reuses capacity
// cleanly, making steady-state drawing completely allocation-free (0 closure allocs).
type Painter struct {
	sink Sink
	cur  DrawState

	clipInline [painterInlineDepth]ClipState
	clipDepth  int
	clipSpill  []ClipState

	xfInline [painterInlineDepth]Mat2D
	xfDepth  int
	xfSpill  []Mat2D

	opInline [painterInlineDepth]float32
	opDepth  int
	opSpill  []float32

	subpixelInline [painterInlineDepth]bool
	subpixelDepth  int
	subpixelSpill  []bool

	scratchCmds [6]PathCmd
	stopScratch []GradientStop
}

// NewPainter constructs a Painter bound to sink.
func NewPainter(sink Sink) *Painter {
	p := &Painter{}
	p.Reset(sink)
	return p
}

// Reset binds p to sink and resets all push/pop stacks to identity state while
// retaining spill-slice capacity for zero-allocation reuse.
func (p *Painter) Reset(sink Sink) {
	if p == nil {
		return
	}
	p.sink = sink
	p.cur = DrawState{
		Transform: Identity2D(),
		Opacity:   1,
	}
	p.clipDepth = 0
	p.clipSpill = p.clipSpill[:0]
	p.xfDepth = 0
	p.xfSpill = p.xfSpill[:0]
	p.opDepth = 0
	p.opSpill = p.opSpill[:0]
	p.subpixelDepth = 0
	p.subpixelSpill = p.subpixelSpill[:0]
}

// SetOrigin resets all stacks to base translation (ox, oy) cleanly so an
// unbalanced PopTransform inside a caller callback cannot wipe the host offset.
func (p *Painter) SetOrigin(ox, oy float32) {
	if p == nil {
		return
	}
	p.clipDepth = 0
	p.clipSpill = p.clipSpill[:0]
	p.xfDepth = 0
	p.xfSpill = p.xfSpill[:0]
	p.opDepth = 0
	p.opSpill = p.opSpill[:0]
	p.subpixelDepth = 0
	p.subpixelSpill = p.subpixelSpill[:0]
	p.cur = DrawState{
		Transform: Translate2D(ox, oy),
		Opacity:   1,
	}
}

// Save captures the current clip, transform, and opacity stack depths with zero allocations.
func (p *Painter) Save() SaveMark {
	if p == nil {
		return SaveMark{}
	}
	return SaveMark{
		clip:     uint16(p.clipDepth),
		xf:       uint16(p.xfDepth),
		op:       uint16(p.opDepth),
		subpixel: uint16(p.subpixelDepth),
	}
}

// Restore unwinds clip, transform, and opacity stacks back to mark.
func (p *Painter) Restore(mark SaveMark) {
	if p == nil {
		return
	}
	for p.clipDepth > int(mark.clip) {
		p.PopClip()
	}
	for p.xfDepth > int(mark.xf) {
		p.PopTransform()
	}
	for p.opDepth > int(mark.op) {
		p.PopOpacity()
	}
	for p.subpixelDepth > int(mark.subpixel) {
		p.PopSubpixelText()
	}
}

// State returns a snapshot of the active Transform, Clip, and Opacity state.
func (p *Painter) State() DrawState {
	if p == nil {
		return DrawState{}
	}
	return p.cur
}

// PushClip pushes an axis-aligned clip rectangle (transformed by current Transform
// and intersected with any active parent clip) onto the clip stack.
func (p *Painter) PushClip(r geom.RectF) {
	p.PushRoundedClip(r, [4]float32{})
}

// PushRoundedClip pushes a rounded clip rectangle onto the clip stack.
func (p *Painter) PushRoundedClip(r geom.RectF, radii [4]float32) {
	if p == nil {
		return
	}
	if p.clipDepth < painterInlineDepth {
		p.clipInline[p.clipDepth] = p.cur.Clip
	} else {
		p.clipSpill = append(p.clipSpill, p.cur.Clip)
	}
	p.clipDepth++

	worldRect := TransformRectF(p.cur.Transform, r)
	nextRadii := radii
	if p.cur.Transform != Identity2D() && IsAxisAlignedMat2D(p.cur.Transform) {
		sx, sy := p.cur.Transform[0], p.cur.Transform[3]
		s := min(sx, sy)
		if s != 1 {
			for i := range nextRadii {
				nextRadii[i] *= s
			}
		}
	}
	if p.cur.Clip.HasClip {
		worldRect = intersectRectF(p.cur.Clip.Rect, worldRect)
		// Preserve parent corner radii only if child bounds did not alter any edge.
		if p.cur.Clip.Radii != ([4]float32{}) && nextRadii == ([4]float32{}) && worldRect == p.cur.Clip.Rect {
			nextRadii = p.cur.Clip.Radii
		}
	}
	p.cur.Clip = ClipState{
		HasClip: true,
		Rect:    worldRect,
		Radii:   nextRadii,
	}
}

// PopClip restores the previous clip state. Extra pops on an empty stack are no-ops.
func (p *Painter) PopClip() {
	if p == nil || p.clipDepth == 0 {
		return
	}
	p.clipDepth--
	if p.clipDepth < painterInlineDepth {
		p.cur.Clip = p.clipInline[p.clipDepth]
	} else {
		idx := len(p.clipSpill) - 1
		p.cur.Clip = p.clipSpill[idx]
		p.clipSpill = p.clipSpill[:idx]
	}
}

// PushTransform pushes a 2D affine matrix multiplied onto the current transform.
func (p *Painter) PushTransform(m Mat2D) {
	if p == nil {
		return
	}
	if p.xfDepth < painterInlineDepth {
		p.xfInline[p.xfDepth] = p.cur.Transform
	} else {
		p.xfSpill = append(p.xfSpill, p.cur.Transform)
	}
	p.xfDepth++
	p.cur.Transform = MulMat2D(p.cur.Transform, m)
}

// PushTranslate pushes a 2D translation transform.
func (p *Painter) PushTranslate(dx, dy float32) {
	if p == nil {
		return
	}
	if IsTranslationMat2D(p.cur.Transform) {
		if p.xfDepth < painterInlineDepth {
			p.xfInline[p.xfDepth] = p.cur.Transform
		} else {
			p.xfSpill = append(p.xfSpill, p.cur.Transform)
		}
		p.xfDepth++
		p.cur.Transform[4] += dx
		p.cur.Transform[5] += dy
		return
	}
	p.PushTransform(Translate2D(dx, dy))
}

// PushScale pushes a 2D scale transform.
func (p *Painter) PushScale(sx, sy float32) {
	p.PushTransform(Scale2D(sx, sy))
}

// PushRotate pushes a 2D rotation transform (radians).
func (p *Painter) PushRotate(rad float32) {
	p.PushTransform(Rotate2D(rad))
}

// PopTransform restores the previous transform state. Extra pops are no-ops.
func (p *Painter) PopTransform() {
	if p == nil || p.xfDepth == 0 {
		return
	}
	p.xfDepth--
	if p.xfDepth < painterInlineDepth {
		p.cur.Transform = p.xfInline[p.xfDepth]
	} else {
		idx := len(p.xfSpill) - 1
		p.cur.Transform = p.xfSpill[idx]
		p.xfSpill = p.xfSpill[:idx]
	}
}

// PushOpacity multiplies the cumulative draw opacity by alpha (clamped to [0, 1]).
func (p *Painter) PushOpacity(alpha float32) {
	if p == nil {
		return
	}
	if p.opDepth < painterInlineDepth {
		p.opInline[p.opDepth] = p.cur.Opacity
	} else {
		p.opSpill = append(p.opSpill, p.cur.Opacity)
	}
	p.opDepth++
	p.cur.Opacity *= clamp01(alpha)
}

// PopOpacity restores the previous opacity multiplier. Extra pops are no-ops.
func (p *Painter) PopOpacity() {
	if p == nil || p.opDepth == 0 {
		return
	}
	p.opDepth--
	if p.opDepth < painterInlineDepth {
		p.cur.Opacity = p.opInline[p.opDepth]
	} else {
		idx := len(p.opSpill) - 1
		p.cur.Opacity = p.opSpill[idx]
		p.opSpill = p.opSpill[:idx]
	}
}

// PushSubpixelText sets whether emitted text glyphs omit settled integer-pixel
// snapping so animated custom Draw text glides smoothly along X and Y.
func (p *Painter) PushSubpixelText(enabled bool) {
	if p == nil {
		return
	}
	if p.subpixelDepth < painterInlineDepth {
		p.subpixelInline[p.subpixelDepth] = p.cur.SubpixelText
	} else {
		p.subpixelSpill = append(p.subpixelSpill, p.cur.SubpixelText)
	}
	p.subpixelDepth++
	p.cur.SubpixelText = enabled
}

// PopSubpixelText restores the previous SubpixelText flag. Extra pops are no-ops.
func (p *Painter) PopSubpixelText() {
	if p == nil || p.subpixelDepth == 0 {
		return
	}
	p.subpixelDepth--
	if p.subpixelDepth < painterInlineDepth {
		p.cur.SubpixelText = p.subpixelInline[p.subpixelDepth]
	} else {
		idx := len(p.subpixelSpill) - 1
		p.cur.SubpixelText = p.subpixelSpill[idx]
		p.subpixelSpill = p.subpixelSpill[:idx]
	}
}

func (p *Painter) canEmit() bool {
	if p == nil || p.sink == nil || p.cur.Opacity <= 0 {
		return false
	}
	if p.cur.Clip.HasClip && (p.cur.Clip.Rect.W <= 0 || p.cur.Clip.Rect.H <= 0) {
		return false
	}
	return true
}

// FillRect draws a solid rectangle r.
func (p *Painter) FillRect(r geom.RectF, color Color) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || color.A <= 0 {
		return
	}
	p.sink.FillRect(&p.cur, r, [4]float32{}, color)
}

// RoundedRect draws a filled rounded rectangle with per-corner radii [TL, TR, BR, BL].
func (p *Painter) RoundedRect(r geom.RectF, radii [4]float32, color Color) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || color.A <= 0 {
		return
	}
	p.sink.FillRect(&p.cur, r, radii, color)
}

// FillRoundedRect draws a filled rounded rectangle with uniform corner radius.
func (p *Painter) FillRoundedRect(r geom.RectF, radius float32, color Color) {
	p.RoundedRect(r, Radii(radius), color)
}

// StrokeRect strokes an unrounded rectangle border inside r without heap allocations.
func (p *Painter) StrokeRect(r geom.RectF, width float32, color Color) {
	p.Border(r, BorderStyle{Width: width, Color: color})
}

// Border strokes a rectangle border inside r.
func (p *Painter) Border(r geom.RectF, style BorderStyle) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || style.Width <= 0 || style.Color.A <= 0 {
		return
	}
	p.sink.Border(&p.cur, r, style)
}

// Shadow renders a drop or inset shadow around r.
func (p *Painter) Shadow(r geom.RectF, style ShadowStyle) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || style.Color.A <= 0 {
		return
	}
	p.sink.Shadow(&p.cur, r, style)
}

// ScratchStops returns a reusable GradientStop slice of length n owned by p
// for zero-allocation dynamic gradient stop construction across Draw calls.
func (p *Painter) ScratchStops(n int) []GradientStop {
	if p == nil || n <= 0 {
		return nil
	}
	if cap(p.stopScratch) < n {
		p.stopScratch = make([]GradientStop, n)
	}
	return p.stopScratch[:n]
}

// FillPath fills a vector path described by cmds.
func (p *Painter) FillPath(cmds []PathCmd, rule FillRule, color Color) {
	if !p.canEmit() || len(cmds) == 0 || color.A <= 0 {
		return
	}
	p.sink.FillPath(&p.cur, cmds, rule, color)
}

// FillCompiledPath fills a pre-hashed Path with zero per-frame path hashing.
func (p *Painter) FillCompiledPath(path Path, rule FillRule, color Color) {
	if !p.canEmit() || path.Empty() || color.A <= 0 {
		return
	}
	p.sink.FillPathBrush(&p.cur, path.cmds, path.hash, rule, SolidBrush(color))
}

// FillPathBrush fills a vector path using brush.
func (p *Painter) FillPathBrush(cmds []PathCmd, rule FillRule, brush Brush) {
	if !p.canEmit() || len(cmds) == 0 || !brushVisible(brush) {
		return
	}
	p.sink.FillPathBrush(&p.cur, cmds, 0, rule, brush)
}

// FillCompiledPathBrush fills a pre-hashed Path using brush with zero per-frame hashing.
func (p *Painter) FillCompiledPathBrush(path Path, rule FillRule, brush Brush) {
	if !p.canEmit() || path.Empty() || !brushVisible(brush) {
		return
	}
	p.sink.FillPathBrush(&p.cur, path.cmds, path.hash, rule, brush)
}

// StrokePath strokes a vector path described by cmds with width in DIPs.
func (p *Painter) StrokePath(cmds []PathCmd, width float32, color Color) {
	if !p.canEmit() || len(cmds) == 0 || width <= 0 || color.A <= 0 {
		return
	}
	p.sink.StrokePath(&p.cur, cmds, width, color)
}

// StrokeCompiledPath strokes a pre-hashed Path with width in DIPs and zero per-frame hashing.
func (p *Painter) StrokeCompiledPath(path Path, width float32, color Color) {
	if !p.canEmit() || path.Empty() || width <= 0 || color.A <= 0 {
		return
	}
	p.sink.StrokePathBrush(&p.cur, path.cmds, path.hash, width, SolidBrush(color))
}

// StrokePathBrush strokes a vector path using brush.
func (p *Painter) StrokePathBrush(cmds []PathCmd, width float32, brush Brush) {
	if !p.canEmit() || len(cmds) == 0 || width <= 0 || !brushVisible(brush) {
		return
	}
	p.sink.StrokePathBrush(&p.cur, cmds, 0, width, brush)
}

// StrokeCompiledPathBrush strokes a pre-hashed Path using brush with zero per-frame hashing.
func (p *Painter) StrokeCompiledPathBrush(path Path, width float32, brush Brush) {
	if !p.canEmit() || path.Empty() || width <= 0 || !brushVisible(brush) {
		return
	}
	p.sink.StrokePathBrush(&p.cur, path.cmds, path.hash, width, brush)
}

func brushVisible(b Brush) bool {
	if b.Kind == BrushSolid {
		return b.Color.A > 0
	}
	for i := range b.Stops {
		if b.Stops[i].Color.A > 0 {
			return true
		}
	}
	return false
}

// Line strokes a straight line segment from a to b with width in DIPs without heap allocation.
func (p *Painter) Line(a, b PtF, width float32, color Color) {
	if !p.canEmit() || width <= 0 || color.A <= 0 {
		return
	}
	p.scratchCmds[0] = PathCmd{Op: PathMove, X0: a.X, Y0: a.Y}
	p.scratchCmds[1] = PathCmd{Op: PathLine, X0: b.X, Y0: b.Y}
	p.sink.StrokePath(&p.cur, p.scratchCmds[:2], width, color)
}

// Circle fills a circle centered at center with radius r without heap allocation.
func (p *Painter) Circle(center PtF, r float32, color Color) {
	if !p.canEmit() || r <= 0 || color.A <= 0 {
		return
	}
	rect := geom.RectF{
		X: float64(center.X - r),
		Y: float64(center.Y - r),
		W: float64(r * 2),
		H: float64(r * 2),
	}
	p.sink.FillRect(&p.cur, rect, [4]float32{r, r, r, r}, color)
}

// StrokeCircle strokes a circle centered at center with radius r and stroke width
// without heap allocation.
func (p *Painter) StrokeCircle(center PtF, r, width float32, color Color) {
	if !p.canEmit() || r <= 0 || width <= 0 || color.A <= 0 {
		return
	}
	const k = float32(0.5522847498)
	kr := r * k
	cx, cy := center.X, center.Y
	p.scratchCmds[0] = PathCmd{Op: PathMove, X0: cx, Y0: cy - r}
	p.scratchCmds[1] = PathCmd{Op: PathCubic, X0: cx + kr, Y0: cy - r, X1: cx + r, Y1: cy - kr, X2: cx + r, Y2: cy}
	p.scratchCmds[2] = PathCmd{Op: PathCubic, X0: cx + r, Y0: cy + kr, X1: cx + kr, Y1: cy + r, X2: cx, Y2: cy + r}
	p.scratchCmds[3] = PathCmd{Op: PathCubic, X0: cx - kr, Y0: cy + r, X1: cx - r, Y1: cy + kr, X2: cx - r, Y2: cy}
	p.scratchCmds[4] = PathCmd{Op: PathCubic, X0: cx - r, Y0: cy - kr, X1: cx - kr, Y1: cy - r, X2: cx, Y2: cy - r}
	p.scratchCmds[5] = PathCmd{Op: PathClose}
	p.sink.StrokePath(&p.cur, p.scratchCmds[:6], width, color)
}

// Image draws a retained GPU image into r with optional rounded corners, UV crop, and tint.
func (p *Painter) Image(r geom.RectF, radii [4]float32, img gpu.ImageHandle, uv geom.RectF, tint Color) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || img.ID == 0 || tint.A <= 0 {
		return
	}
	p.sink.Image(&p.cur, r, radii, img, uv, tint)
}

// Texture draws a registered ExternalTexture handle into r with optional rounded
// corners, UV crop, tint, and nearest-neighbor sampling hint.
func (p *Painter) Texture(r geom.RectF, radii [4]float32, tex gpu.TextureHandle, uv geom.RectF, tint Color, filterNearest bool) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || !tex.Valid() || tint.A <= 0 {
		return
	}
	if ts, ok := p.sink.(ExternalTextureSink); ok {
		ts.ExternalTexture(&p.cur, r, radii, tex, uv, tint, filterNearest)
	}
}

// TextColorSpan overrides the default glyph color for runes in [Start, End).
// Spans must be non-overlapping and sorted by Start ascending.
type TextColorSpan struct {
	Start int
	End   int
	Color Color
}

// Text renders a shaped text.Layout positioned at pos (top-left of layout) with color.
func (p *Painter) Text(pos PtF, layout *text.Layout, color Color) {
	if !p.canEmit() || layout == nil || len(layout.Lines) == 0 || color.A <= 0 {
		return
	}
	p.sink.Text(&p.cur, pos, layout, color)
}

// TextColored renders a shaped text.Layout with per-rune color overrides sorted by Start.
func (p *Painter) TextColored(pos PtF, layout *text.Layout, color Color, spans []TextColorSpan) {
	if !p.canEmit() || layout == nil || len(layout.Lines) == 0 {
		return
	}
	if len(spans) == 0 {
		p.Text(pos, layout, color)
		return
	}
	p.sink.TextColored(&p.cur, pos, layout, color, spans)
}

// OverlayFill draws an overlay highlight/selection fill into r.
func (p *Painter) OverlayFill(r geom.RectF, radii [4]float32, color Color) {
	if !p.canEmit() || r.W <= 0 || r.H <= 0 || color.A <= 0 {
		return
	}
	p.sink.OverlayFill(&p.cur, r, radii, color)
}
