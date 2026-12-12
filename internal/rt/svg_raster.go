package rt

import (
	"image"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/gfx/svgbridge"
	"github.com/ekesti/etch/internal/gpu/software"
)

var svgRaster struct {
	mu       sync.Mutex
	rend     *software.Renderer
	store    SceneStore
	txn      *SceneTxn
	enc      *Encoder
	work     scene.GPUScene
	curveTbl *scene.CurveTable
}

// RasterizeSVG renders doc via EmitSVG and the L1 software renderer into an
// unpremultiplied px-by-px NRGBA image on a transparent background.
func RasterizeSVG(doc *svg.Doc, px int, scale float32, opts svg.DrawOptions) *image.NRGBA {
	if doc == nil || px <= 0 {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	dip := float64(px) / float64(scale)
	svgRaster.mu.Lock()
	defer svgRaster.mu.Unlock()
	if svgRaster.rend == nil {
		svgRaster.rend, svgRaster.enc, svgRaster.curveTbl = software.NewRenderer(px, px, scale), NewEncoder(), scene.NewCurveTable()
	} else {
		_ = svgRaster.rend.Resize(px, px, scale)
	}
	svgRaster.rend.ResetSession()
	svgRaster.curveTbl.Clear()
	svgRaster.txn = svgRaster.store.BeginTxn(svgRaster.txn)
	svgRaster.txn.Gen, svgRaster.txn.LayoutWidth, svgRaster.txn.LayoutHeight, svgRaster.txn.Scale, svgRaster.txn.FullReplace = 1, float32(dip), float32(dip), scale, true
	svgRaster.enc.BeginScene(svgRaster.txn, true)
	svgRaster.enc.SetCurveTable(svgRaster.curveTbl)
	EmitSVG(svgRaster.enc, doc, geom.RectF{W: dip, H: dip}, 1, opts, nil)
	svgRaster.enc.CommitSegment(1, 0, 0, false, false, nil)
	svgRaster.enc.EndScene()
	var meta SceneMeta
	svgRaster.store.ApplyTxn(svgRaster.txn, &svgRaster.work, &meta, nil, nil, nil, false)
	svgRaster.work.CurveShapes, svgRaster.work.CurveSegs, svgRaster.work.CurveBands, svgRaster.work.CurveIndices = svgRaster.curveTbl.Shapes(), svgRaster.curveTbl.Segs(), svgRaster.curveTbl.Bands(), svgRaster.curveTbl.Indices()
	_, _ = svgRaster.rend.Render(&svgRaster.work, nil, gpu.Resources{})
	svgRaster.work.CurveShapes, svgRaster.work.CurveSegs, svgRaster.work.CurveBands, svgRaster.work.CurveIndices = nil, nil, nil, nil
	pix := svgRaster.rend.Pixels()
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	for i := 0; i < px*px*4; i += 4 {
		if a := pix[i+3]; a == 255 {
			copy(img.Pix[i:i+4], pix[i:i+4])
		} else if a != 0 {
			img.Pix[i+3] = a
			h := int(a) / 2
			for c := range 3 {
				img.Pix[i+c] = uint8(min(255, (int(pix[i+c])*255+h)/int(a)))
			}
		}
	}
	return img
}

// EmitSVG emits doc into enc within rect using curOp and opts, returning the curve count emitted.
func EmitSVG(enc *Encoder, doc *svg.Doc, rect geom.RectF, curOp float32, opts svg.DrawOptions, drawText func(x, y float32, layout *text.Layout, col [4]float32)) uint32 {
	if enc == nil || doc == nil || rect.W <= 0 || rect.H <= 0 || curOp <= 0 {
		return 0
	}
	sink := svgEncoderSink{enc: enc, curOp: curOp, drawText: drawText}
	doc.Emit(&sink, rect, opts)
	return sink.emitted
}

type svgEncoderSink struct {
	enc      *Encoder
	curOp    float32
	opStk    []float32
	drawText func(x, y float32, layout *text.Layout, col [4]float32)
	emitted  uint32
}

func (s *svgEncoderSink) PushTransform(m scene.Transform2D)                { s.enc.PushLocalTransform2D(m, false) }
func (s *svgEncoderSink) PopTransform()                                  { s.enc.PopTransform() }
func (s *svgEncoderSink) PopClip()                                       { s.enc.PopClip() }
func (s *svgEncoderSink) PushOpacity(op float32)                         { s.opStk = append(s.opStk, s.curOp); s.curOp *= min(max(op, 0), 1) }
func (s *svgEncoderSink) FillPath(p svg.Path, r svg.FillRule, pt svg.Paint) { s.emitPath(p, r, pt) }
func (s *svgEncoderSink) PushClipRect(r geom.RectF, radii [4]float32) {
	var fl uint32
	if radii != ([4]float32{}) && radii[0] == radii[1] && radii[1] == radii[2] && radii[2] == radii[3] {
		fl = uint32(scene.ClipFlagUniform)
	}
	s.enc.PushClipRect([4]float32{float32(r.X), float32(r.Y), float32(r.W), float32(r.H)}, radii, fl)
}
func (s *svgEncoderSink) PopOpacity() {
	if n := len(s.opStk); n > 0 {
		s.curOp, s.opStk = s.opStk[n-1], s.opStk[:n-1]
	}
}
func (s *svgEncoderSink) StrokePath(p svg.Path, st svg.StrokeStyle, paint svg.Paint) {
	if cmds := svg.ExpandStroke(p.Cmds, st); len(cmds) > 0 {
		s.emitPath(svg.Path{Cmds: cmds}, svg.FillNonZero, paint)
	}
}
func (s *svgEncoderSink) DrawText(x, y float32, l *text.Layout, paint svg.Paint) {
	if s.drawText != nil && l != nil {
		s.drawText(x, y, l, [4]float32{paint.Color[0] * s.curOp, paint.Color[1] * s.curOp, paint.Color[2] * s.curOp, paint.Color[3] * s.curOp})
	}
}

func (s *svgEncoderSink) emitPath(p svg.Path, rule svg.FillRule, paint svg.Paint) {
	if p.Empty() || s.curOp <= 0 {
		return
	}
	shapeID, bbox, shared, ok := s.enc.InternCurve(p.Hash, true, func(b *scene.CurveBuilder) { svgbridge.PathBuildCurve(p, b) })
	if !ok || shapeID == 0 {
		return
	}
	var fl scene.ItemFlags
	if rule == svg.FillEvenOdd {
		fl |= scene.FlagCurveEvenOdd
	}
	if paint.Kind == svg.PaintSolid {
		if col := [4]float32{paint.Color[0] * s.curOp, paint.Color[1] * s.curOp, paint.Color[2] * s.curOp, paint.Color[3] * s.curOp}; col[3] > 0 {
			s.enc.EmitCurve(shapeID, bbox, shared, fl, col)
			s.emitted++
		}
		return
	}
	if bbox[2] <= bbox[0] || bbox[3] <= bbox[1] {
		return
	}
	b, gFl, ok := svgbridge.PaintToBrushGPU(paint, uint16(s.enc.GradStopCount()), s.curOp, func(st scene.GradientStopGPU) { s.enc.AppendGradStop(st) })
	if !ok {
		return
	}
	s.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpPush, Opacity: 1})
	s.enc.PushLayer(scene.LayerOp{Kind: scene.LayerOpMaskBegin, Mask: scene.MaskAlpha, Opacity: 1})
	s.enc.EmitCurve(shapeID, bbox, shared, fl, [4]float32{1, 1, 1, 1})
	s.emitted++
	s.enc.PopLayer()
	bIdx := s.enc.AppendBrush(b)
	s.enc.EmitItem(scene.KindGradient, bIdx, 0, scene.PackXFFlags(s.enc.CurrentTransform(), gFl), [4]float32{bbox[0], bbox[1], bbox[2] - bbox[0], bbox[3] - bbox[1]}, b.Color0, [4]float32{}, 0, bbox, scene.BucketUnified)
	s.enc.PopLayer()
}
