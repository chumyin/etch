package gpu

import (
	"math"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// RDGLoweringMode selects the hardware render-dependency-graph lowering path.
type RDGLoweringMode uint8

const (
	RDGLowerTBDRMemoryless RDGLoweringMode = iota
	RDGLowerIMRL2Scratch
)

// RDGPassKind identifies a logical pass inside a compiled RDGPlan.
type RDGPassKind uint8

const (
	RDGPassScatterPatch RDGPassKind = iota
	RDGPassGPUCull
	RDGPassMainRender
	RDGPassLayerPush
	RDGPassLayerPop
	RDGPassScratchGroup
	RDGPassComputeROIBlur
	RDGPassExport
)

// RDGTargetFormat selects the pixel/depth storage format for an RDG target.
type RDGTargetFormat uint8

const (
	RDGFormatBGRA8Unorm RDGTargetFormat = iota
	RDGFormatRGBA8Unorm
	RDGFormatDepth32F
)

// RDGTargetDesc describes a pointer-free RDG transient, compute, or export target.
type RDGTargetDesc struct {
	ID, ExportID                       uint16
	Memoryless, Persistent, Exportable bool
	Format                             RDGTargetFormat
	Width, Height                      uint32
	TempSlotRect                       geom.RectF
}

// RDGPass describes a pointer-free compiled pass in execution order.
type RDGPass struct {
	Kind                                                                 RDGPassKind
	Blend                                                                scene.BlendMode
	Mask                                                                 scene.MaskMode
	SampleNearest, UseScissoredPerGroup, UseLocalRead, EmitExportBarrier bool
	EffectPad                                                            uint16
	SpanStart, SpanCount                                                 uint32
	LayerOpIdx, TargetIdx, SecondaryTargetIdx                            int32
	BlurRadius                                                           float32
	CopyROI, AtlasSlotRect, MaskSlotRect                                 geom.RectF
}

// RDGPlan holds the compiled hardware-lowered target descriptors and pass sequence.
type RDGPlan struct {
	Mode             RDGLoweringMode
	CullMode         scene.CullMode
	Targets          []RDGTargetDesc
	Passes           []RDGPass
	ScratchBytesUsed uint32
}

// Reset clears the plan while retaining slice capacities for 0-alloc reuse.
func (p *RDGPlan) Reset() {
	p.Mode, p.CullMode, p.ScratchBytesUsed = 0, 0, 0
	p.Targets, p.Passes = p.Targets[:0], p.Passes[:0]
}

type rdgLayerFrame struct {
	opIdx, tgtIdx, maskTgtIdx    int32
	op                           scene.LayerOp
	maskMode                     scene.MaskMode
	spanStart                    uint32
	memless, useLocal, scissored bool
	roi, slotRect, maskRect      geom.RectF
}

// RDGCompiler lowers a GPUScene into a backend-adapted RDGPlan with 0 allocs warm.
type RDGCompiler struct {
	stack                []rdgLayerFrame
	tmpPasses            []RDGPass
	atlasX, atlasY, rowH uint32
}

// Compile lowers sc into dst for caps, cullMode, and viewport.
func (c *RDGCompiler) Compile(sc *scene.GPUScene, caps Caps, cullMode scene.CullMode, viewport geom.RectF, dst *RDGPlan) {
	if dst == nil {
		return
	}
	dst.Reset()
	dst.CullMode, dst.Mode = cullMode, RDGLowerIMRL2Scratch
	if ((caps.Backend == BackendMetal && caps.UnifiedMemory) || caps.HasLazilyAllocated) && caps.MaxMemorylessDepth > 0 {
		dst.Mode = RDGLowerTBDRMemoryless
	}
	if sc == nil {
		return
	}
	allowLocalRead := dst.Mode == RDGLowerTBDRMemoryless && caps.Backend == BackendVulkan && caps.HasLazilyAllocated
	scratchBudget := max(caps.IMRScratchBudgetBytes, DefaultIMRScratchBudgetBytes)
	vp, scale := viewport, sc.Scale
	if vp.W <= 0 || vp.H <= 0 {
		vp = geom.RectF{W: float64(sc.LayoutWidth), H: float64(sc.LayoutHeight)}
	}
	if scale <= 0 {
		scale = 1
	}
	c.stack, c.atlasX, c.atlasY, c.rowH = c.stack[:0], 0, 0, 0
	if len(sc.Patches) > 0 {
		dst.Passes = append(dst.Passes, RDGPass{Kind: RDGPassScatterPatch, LayerOpIdx: -1, TargetIdx: -1, SecondaryTargetIdx: -1})
	}
	if cullMode == scene.CullGPU {
		dst.Passes = append(dst.Passes, RDGPass{Kind: RDGPassGPUCull, LayerOpIdx: -1, TargetIdx: -1, SecondaryTargetIdx: -1})
	}
	curSpan, numSpans := uint32(0), uint32(len(sc.Spans))
	for opIdx, op := range sc.LayerOps {
		if targetSpan := min(op.SpanIdx, numSpans); targetSpan > curSpan {
			curTgt, curOpIdx, curLocal, curROI := int32(-1), int32(-1), false, geom.RectF{}
			if n := len(c.stack); n > 0 {
				curTgt, curOpIdx, curLocal, curROI = c.stack[n-1].tgtIdx, c.stack[n-1].opIdx, c.stack[n-1].useLocal, c.stack[n-1].roi
			}
			dst.Passes = append(dst.Passes, RDGPass{Kind: RDGPassMainRender, SpanStart: curSpan, SpanCount: targetSpan - curSpan, LayerOpIdx: curOpIdx, TargetIdx: curTgt, SecondaryTargetIdx: -1, UseLocalRead: curLocal, CopyROI: curROI})
			curSpan = targetSpan
		}
		switch op.Kind {
		case scene.LayerOpPush, scene.LayerOpMaskBegin:
			memless := dst.Mode == RDGLowerTBDRMemoryless && len(c.stack)+1 <= int(caps.MaxMemorylessDepth) && op.EffectPad == 0
			roi, w, h := clampAndPixels(padRectIf(!memless, op.Bounds, op.EffectPad), vp, scale)
			frame := rdgLayerFrame{opIdx: int32(opIdx), op: op, tgtIdx: int32(len(dst.Targets)), maskTgtIdx: -1, spanStart: curSpan, memless: memless, useLocal: memless && allowLocalRead, roi: roi, slotRect: roi}
			if !memless {
				if bytes := uint64(w) * uint64(h) * 4; uint64(dst.ScratchBytesUsed)+bytes <= uint64(scratchBudget) {
					dst.ScratchBytesUsed += uint32(bytes)
					if c.atlasX > 0 && c.atlasX+w > 2048 {
						c.atlasX, c.atlasY, c.rowH = 0, c.atlasY+c.rowH, 0
					}
					frame.slotRect, c.atlasX, c.rowH = geom.RectF{X: float64(c.atlasX), Y: float64(c.atlasY), W: float64(w), H: float64(h)}, c.atlasX+w, max(c.rowH, h)
				} else {
					frame.scissored = true
				}
			}
			dst.Targets = append(dst.Targets, RDGTargetDesc{ID: uint16(frame.tgtIdx + 1), Width: w, Height: h, Format: RDGFormatBGRA8Unorm, Memoryless: memless, TempSlotRect: frame.slotRect})
			c.stack = append(c.stack, frame)
			if memless {
				dst.Passes = append(dst.Passes, RDGPass{Kind: RDGPassLayerPush, Blend: op.Blend, Mask: op.Mask, UseLocalRead: frame.useLocal, SpanStart: curSpan, LayerOpIdx: frame.opIdx, TargetIdx: frame.tgtIdx, SecondaryTargetIdx: -1, CopyROI: frame.roi})
			}
		case scene.LayerOpPop, scene.LayerOpMaskEnd:
			if len(c.stack) == 0 {
				continue
			}
			f := c.stack[len(c.stack)-1]
			c.stack = c.stack[:len(c.stack)-1]
			if op.Kind == scene.LayerOpMaskEnd && len(c.stack) > 0 {
				p := &c.stack[len(c.stack)-1]
				p.maskTgtIdx, p.maskMode, p.maskRect = f.tgtIdx, f.op.Mask, f.slotRect
			}
			pass := RDGPass{
				Kind: RDGPassScratchGroup, Blend: f.op.Blend, Mask: f.op.Mask, EffectPad: f.op.EffectPad, SampleNearest: !f.memless, UseScissoredPerGroup: f.scissored, UseLocalRead: f.useLocal,
				SpanStart: f.spanStart, SpanCount: curSpan - f.spanStart, LayerOpIdx: f.opIdx, TargetIdx: f.tgtIdx, SecondaryTargetIdx: f.maskTgtIdx, CopyROI: f.roi, AtlasSlotRect: f.slotRect, MaskSlotRect: f.maskRect,
			}
			if f.memless {
				pass.Kind = RDGPassLayerPop
			}
			if f.op.Kind == scene.LayerOpMaskBegin {
				pass.SecondaryTargetIdx, pass.MaskSlotRect = f.tgtIdx, f.slotRect
			}
			if f.maskMode != 0 {
				pass.Mask = f.maskMode
			}
			dst.Passes = append(dst.Passes, pass)
		case scene.LayerOpBackdrop, scene.LayerOpEffect, scene.LayerOpExport:
			isExport := op.Kind == scene.LayerOpExport
			roi, w, h := op.Bounds, uint32(0), uint32(0)
			if isExport && op.ExportOnly && roi.W > 0 && roi.H > 0 {
				w, h = max(uint32(math.Ceil(roi.W*float64(scale))), 1), max(uint32(math.Ceil(roi.H*float64(scale))), 1)
			} else {
				roi, w, h = clampAndPixels(padRectIf(!isExport, op.Bounds, op.EffectPad), vp, scale)
			}
			tgtIdx := int32(len(dst.Targets))
			tgt := RDGTargetDesc{ID: uint16(tgtIdx + 1), Width: w, Height: h, Format: RDGFormatRGBA8Unorm, TempSlotRect: roi}
			pass := RDGPass{Kind: RDGPassComputeROIBlur, EffectPad: op.EffectPad, SpanStart: curSpan, LayerOpIdx: int32(opIdx), TargetIdx: tgtIdx, SecondaryTargetIdx: -1, BlurRadius: op.BlurRadius, CopyROI: roi}
			if isExport {
				tgt.Format, tgt.ExportID, tgt.Persistent, tgt.Exportable = RDGFormatBGRA8Unorm, op.ExportID, true, true
				pass.Kind, pass.EffectPad, pass.BlurRadius, pass.EmitExportBarrier = RDGPassExport, 0, 0, true
				if op.ExportOnly && op.SpanIdx < numSpans {
					pass.SpanStart, pass.SpanCount = op.SpanIdx, 1
					curSpan = max(curSpan, op.SpanIdx+1)
				}
			}
			dst.Targets, dst.Passes = append(dst.Targets, tgt), append(dst.Passes, pass)
		}
	}
	if numSpans > curSpan || len(sc.LayerOps) == 0 {
		dst.Passes = append(dst.Passes, RDGPass{Kind: RDGPassMainRender, SpanStart: curSpan, SpanCount: numSpans - curSpan, LayerOpIdx: -1, TargetIdx: -1, SecondaryTargetIdx: -1})
	}
	c.coalesceScratchPasses(dst)
	c.hoistScratchPrePasses(dst)
}
func padRectIf(enable bool, r geom.RectF, pad uint16) geom.RectF {
	if !enable || pad == 0 {
		return r
	}
	p := float64(pad)
	return geom.RectF{X: r.X - p, Y: r.Y - p, W: r.W + 2*p, H: r.H + 2*p}
}
func (c *RDGCompiler) coalesceScratchPasses(dst *RDGPlan) {
	ps := dst.Passes
	for i := 0; i+3 < len(ps); i++ {
		j := i
		for ; j+1 < len(ps) && ps[j].Kind == RDGPassMainRender && ps[j].TargetIdx >= 0 && ps[j].SecondaryTargetIdx < 0 && !dst.Targets[ps[j].TargetIdx].Memoryless && ps[j+1].Kind == RDGPassScratchGroup && ps[j+1].TargetIdx == ps[j].TargetIdx && ps[j+1].SecondaryTargetIdx < 0; j += 2 {
			a, overlap := ps[j+1].CopyROI, false
			for k := i + 1; k < j && !overlap; k += 2 {
				b := ps[k].CopyROI
				overlap = a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
			}
			if overlap {
				break
			}
		}
		if j-i >= 4 {
			c.tmpPasses = c.tmpPasses[:0]
			for k := i; k < j; k += 2 {
				c.tmpPasses = append(c.tmpPasses, ps[k])
			}
			for k := i + 1; k < j; k += 2 {
				c.tmpPasses = append(c.tmpPasses, ps[k])
			}
			copy(ps[i:j], c.tmpPasses)
			i = j - 1
		}
	}
}
func (c *RDGCompiler) hoistScratchPrePasses(dst *RDGPlan) {
	ps := dst.Passes
	firstRender := 0
	for firstRender < len(ps) && (ps[firstRender].Kind == RDGPassScatterPatch || ps[firstRender].Kind == RDGPassGPUCull) {
		firstRender++
	}
	batchStart := firstRender
	for batchStart < len(ps) && ps[batchStart].Kind == RDGPassMainRender && ps[batchStart].TargetIdx < 0 {
		batchStart++
	}
	if batchStart == firstRender || batchStart >= len(ps) {
		return
	}
	batchEnd := batchStart
	for batchEnd < len(ps) {
		p := &ps[batchEnd]
		if p.Kind != RDGPassMainRender || p.TargetIdx < 0 || int(p.TargetIdx) >= len(dst.Targets) ||
			dst.Targets[p.TargetIdx].Memoryless || p.UseScissoredPerGroup || p.SecondaryTargetIdx >= 0 {
			break
		}
		batchEnd++
	}
	if batchEnd == batchStart {
		return
	}
	// Move independent top-level ScratchRT pre-render passes before MainRender(mainFB) to avoid mid-frame mainFB Store+Load flush.
	c.tmpPasses = append(c.tmpPasses[:0], ps[batchStart:batchEnd]...)
	c.tmpPasses = append(c.tmpPasses, ps[firstRender:batchStart]...)
	copy(ps[firstRender:batchEnd], c.tmpPasses)
}
func clampAndPixels(r, bounds geom.RectF, scale float32) (geom.RectF, uint32, uint32) {
	if r.W <= 0 || r.H <= 0 {
		return geom.RectF{}, 0, 0
	}
	if bounds.W > 0 && bounds.H > 0 {
		x0, y0, x1, y1 := max(r.X, bounds.X), max(r.Y, bounds.Y), min(r.X+r.W, bounds.X+bounds.W), min(r.Y+r.H, bounds.Y+bounds.H)
		if x1 <= x0 || y1 <= y0 {
			return geom.RectF{}, 0, 0
		}
		r = geom.RectF{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	return r, max(uint32(math.Ceil(r.W*float64(scale))), 1), max(uint32(math.Ceil(r.H*float64(scale))), 1)
}
