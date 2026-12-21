package rt

import (
	"image"
	"sync"
	"sync/atomic"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/gfx/svg"
	"ekesti.dev/etch/gfx/text"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
	"ekesti.dev/etch/internal/gfx/svgbridge"
	"ekesti.dev/etch/internal/gpu/software"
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

var svgSinkFast atomic.Pointer[svgEncoderSink]

var svgSinkPool = sync.Pool{
	New: func() any {
		s := new(svgEncoderSink)
		s.visitFn = s.visit
		s.buildCurveFn = s.buildCurve
		s.appendGradStopFn = s.appendGradStop
		return s
	},
}

func acquireSVGSink() *svgEncoderSink {
	if s := svgSinkFast.Swap(nil); s != nil {
		return s
	}
	return svgSinkPool.Get().(*svgEncoderSink)
}

func releaseSVGSink(s *svgEncoderSink) {
	s.enc = nil
	s.drawText = nil
	s.curPath = svg.Path{}
	s.opStk = nil
	s.paramAlphaEx = s.paramAlphaEx[:0]
	if !svgSinkFast.CompareAndSwap(nil, s) {
		svgSinkPool.Put(s)
	}
}

// EmitSVG emits doc into enc within rect using curOp and opts, returning the curve count emitted.
func EmitSVG(enc *Encoder, doc *svg.Doc, rect geom.RectF, curOp float32, opts svg.DrawOptions, drawText func(x, y float32, layout *text.Layout, col [4]float32)) uint32 {
	emitted, _, _ := EmitSVGParams(enc, doc, rect, curOp, opts, drawText, false)
	return emitted
}

// EmitSVGParams emits doc into enc like EmitSVG. When dynamicColor is true, every solid item
// whose paint resolves from CurrentColor (or every solid item when opts.HasOverride is true)
// binds via FlagParamColor to a contiguous range of ParamEntry slots [paramStart, paramStart+paramCount)
// allocated in enc—one per distinct opacity level, with ParamEntry.Scalars[0] holding that bucket's
// opacity weight in (0, 1]. Explicit non-currentColor shapes and gradients remain static.
func EmitSVGParams(enc *Encoder, doc *svg.Doc, rect geom.RectF, curOp float32, opts svg.DrawOptions, drawText func(x, y float32, layout *text.Layout, col [4]float32), dynamicColor bool) (emitted uint32, paramStart scene.ParamID, paramCount uint16) {
	if enc == nil || doc == nil || rect.W <= 0 || rect.H <= 0 || curOp <= 0 {
		return 0, 0, 0
	}
	if dynamicColor {
		opts.PreserveDynamicPaint = true
	}
	s := acquireSVGSink()
	s.enc = enc
	s.curOp = curOp
	s.opStk = s.opBuf[:0]
	s.drawText = drawText
	s.dynColor = dynamicColor
	s.overrideAll = opts.HasOverride
	s.paramStart = 0
	s.paramCount = 0
	s.paramAlphaEx = s.paramAlphaEx[:0]
	s.emitted = 0
	defer releaseSVGSink(s)
	doc.Emit(rect, opts, s.visitFn)
	return s.emitted, s.paramStart, s.paramCount
}

type svgEncoderSink struct {
	enc              *Encoder
	curOp            float32
	opBuf            [8]float32
	opStk            []float32
	drawText         func(x, y float32, layout *text.Layout, col [4]float32)
	dynColor         bool
	overrideAll      bool
	paramStart       scene.ParamID
	paramCount       uint16
	paramAlphas      [8]float32
	paramAlphaEx     []float32
	emitted          uint32
	curPath          svg.Path
	visitFn          func(*svg.Op)
	buildCurveFn     func(*scene.CurveBuilder)
	appendGradStopFn func(scene.GradientStopGPU)
}

func (s *svgEncoderSink) allocColorParam(paintAlpha float32, initialCol [4]float32) scene.ParamID {
	if paintAlpha <= 0 {
		paintAlpha = 1
	}
	eff := paintAlpha * s.curOp
	n := int(s.paramCount)
	inN := min(n, len(s.paramAlphas))
	for i := range inN {
		if d := s.paramAlphas[i] - eff; d > -1e-4 && d < 1e-4 {
			return s.paramStart + scene.ParamID(i)
		}
	}
	for i, a := range s.paramAlphaEx {
		if d := a - eff; d > -1e-4 && d < 1e-4 {
			return s.paramStart + scene.ParamID(len(s.paramAlphas)+i)
		}
	}
	pid := s.enc.AllocParam(scene.ParamEntry{Color: initialCol, Scalars: [4]float32{eff}})
	if pid == 0 {
		return 0
	}
	if s.paramCount == 0 {
		s.paramStart = pid
	}
	if n < len(s.paramAlphas) {
		s.paramAlphas[n] = eff
	} else {
		s.paramAlphaEx = append(s.paramAlphaEx, eff)
	}
	s.paramCount++
	return pid
}

func (s *svgEncoderSink) buildCurve(b *scene.CurveBuilder) {
	svgbridge.PathBuildCurve(s.curPath, b)
}

func (s *svgEncoderSink) appendGradStop(st scene.GradientStopGPU) {
	s.enc.AppendGradStop(st)
}

func (s *svgEncoderSink) visit(op *svg.Op) {
	switch op.Kind {
	case svg.OpPushTransform:
		s.enc.PushLocalTransform2D(op.Transform, false)
	case svg.OpPopTransform:
		s.enc.PopTransform()
	case svg.OpPushClip:
		var fl uint32
		if op.Radii != ([4]float32{}) && op.Radii[0] == op.Radii[1] && op.Radii[1] == op.Radii[2] && op.Radii[2] == op.Radii[3] {
			fl = uint32(scene.ClipFlagUniform)
		}
		s.enc.PushClipRect([4]float32{float32(op.Rect.X), float32(op.Rect.Y), float32(op.Rect.W), float32(op.Rect.H)}, op.Radii, fl)
	case svg.OpPopClip:
		s.enc.PopClip()
	case svg.OpPushOpacity:
		s.opStk = append(s.opStk, s.curOp)
		s.curOp *= min(max(op.Opacity, 0), 1)
	case svg.OpPopOpacity:
		if n := len(s.opStk); n > 0 {
			s.curOp, s.opStk = s.opStk[n-1], s.opStk[:n-1]
		}
	case svg.OpFillPath:
		s.emitPath(op.Path, op.FillRule, op.Paint)
	case svg.OpStrokePath:
		if exp := op.ExpandStroke(); !exp.Empty() {
			s.emitPath(exp, svg.FillNonZero, op.Paint)
		}
	case svg.OpDrawText:
		if s.curOp > 0 && s.drawText != nil && op.TextLayout != nil {
			col := [4]float32{op.Paint.Color[0] * s.curOp, op.Paint.Color[1] * s.curOp, op.Paint.Color[2] * s.curOp, op.Paint.Color[3] * s.curOp}
			before := s.enc.ItemCount()
			s.drawText(op.TextX, op.TextY, op.TextLayout, col)
			if s.dynColor && op.Paint.AlphaScale > 0 && (s.overrideAll || op.Paint.CurrentColor) {
				if after := s.enc.ItemCount(); after > before {
					if pid := s.allocColorParam(op.Paint.AlphaScale, col); pid != 0 {
						for slot := uint32(before); slot < uint32(after); slot++ {
							s.enc.SetItemParam(slot, pid)
						}
					}
				}
			}
		}
	}
}

func (s *svgEncoderSink) emitPath(p svg.Path, rule svg.FillRule, paint svg.Paint) {
	if p.Empty() || s.curOp <= 0 {
		return
	}
	s.curPath = p
	shapeID, bbox, shared, ok := s.enc.InternCurve(p.Hash(), true, s.buildCurveFn)
	s.curPath = svg.Path{}
	if !ok || shapeID == 0 {
		return
	}
	var fl scene.ItemFlags
	if rule == svg.FillEvenOdd {
		fl |= scene.FlagCurveEvenOdd
	}
	if paint.Kind == svg.PaintSolid {
		col := [4]float32{paint.Color[0] * s.curOp, paint.Color[1] * s.curOp, paint.Color[2] * s.curOp, paint.Color[3] * s.curOp}
		bindDyn := s.dynColor && paint.AlphaScale > 0 && (s.overrideAll || paint.CurrentColor)
		if col[3] > 0 || bindDyn {
			h := s.enc.emitCurve(shapeID, bbox, shared, fl, col, bindDyn)
			s.emitted++
			if bindDyn && h.Gen != 0 {
				if pid := s.allocColorParam(paint.AlphaScale, col); pid != 0 {
					s.enc.SetItemParam(h.Slot, pid)
				}
			}
		}
		return
	}
	if bbox[2] <= bbox[0] || bbox[3] <= bbox[1] {
		return
	}
	b, gFl, ok := svgbridge.PaintToBrushGPU(paint, uint16(s.enc.GradStopCount()), s.curOp, s.appendGradStopFn)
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
