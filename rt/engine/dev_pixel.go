package engine

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	backend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type surfacePixelCapture struct {
	plan     scene.FramePlan
	hasPlan  bool
	rgba     []byte
	stride   int
	fullW    int
	fullH    int
	scale    float32
	backend  string
	frameSeq uint64
	renderMS float64
}

func (s *Surface) captureSurfacePixels(pref string, wantScale float32, needPlan bool) (surfacePixelCapture, error) {
	rawCap, err := s.runOnSurface(func() (any, error) {
		if s.sc == nil {
			return nil, errors.New("surface scene unavailable")
		}
		vp := s.viewport
		sc := s.scale
		if sc <= 0 {
			sc = 1
		}
		w, h := vp.Dx(), vp.Dy()
		if w <= 0 || h <= 0 {
			return nil, errors.New("surface viewport is empty")
		}
		targetScale := sc
		if wantScale > 0 && wantScale != sc {
			targetScale = wantScale
			w = max(int(float64(w)*float64(targetScale)/float64(sc)+0.5), 1)
			h = max(int(float64(h)*float64(targetScale)/float64(sc)+0.5), 1)
		}
		targetVP := image.Rect(0, 0, w, h)
		frameSeq := s.frameSeq.Load()
		prefTrimmed := strings.TrimSpace(pref)
		wantAuto := prefTrimmed == "" || strings.EqualFold(prefTrimmed, "auto")

		var plan scene.FramePlan
		snapOK := false
		if needPlan {
			if targetScale == sc {
				plan, snapOK = s.sc.SnapshotPlan(targetVP, targetScale)
			}
			if !snapOK {
				if compiled := s.sc.Compile(targetVP, targetScale, 0); compiled != nil {
					plan = *compiled
					snapOK = true
				}
			}
		}

		// Fast zero-render path when live renderer supports direct readback and size/scale match.
		if wantAuto && targetScale == sc && s.driver != nil && s.driver.Renderer() != nil {
			r := s.driver.Renderer()
			t0 := time.Now()
			if pix, stride, ok := backend.ReadbackDirect(r, w, h); ok {
				return surfacePixelCapture{
					plan:     plan,
					hasPlan:  snapOK,
					rgba:     pix,
					stride:   stride,
					fullW:    w,
					fullH:    h,
					scale:    targetScale,
					backend:  r.Caps().Backend.String(),
					frameSeq: frameSeq,
					renderMS: float64(time.Since(t0).Microseconds()) / 1000.0,
				}, nil
			}
		}

		if !snapOK {
			if targetScale == sc {
				plan, snapOK = s.sc.SnapshotPlan(targetVP, targetScale)
			}
			if !snapOK {
				compiled := s.sc.Compile(targetVP, targetScale, 0)
				if compiled == nil {
					return nil, errors.New("failed to compile scene")
				}
				plan = *compiled
				snapOK = true
			}
		}
		backend.MarkFullSyncPlan(&plan)

		var res gpu.Resources
		if s.rt != nil {
			res = s.rt.Resources()
			if prefTrimmed == "" && s.rt.Backend != "" {
				prefTrimmed = s.rt.Backend
			}
		}
		d := s.ensureDev()
		d.mu.Lock()
		if d.captureCache == nil {
			d.captureCache = &backend.CaptureCache{}
		}
		cache := d.captureCache
		d.mu.Unlock()

		rgba, stride, usedBackend, renderDur, capErr := cache.CapturePlan(prefTrimmed, &plan, res, w, h, targetScale)
		if capErr != nil {
			return nil, capErr
		}
		return surfacePixelCapture{
			plan:     plan,
			hasPlan:  snapOK,
			rgba:     rgba,
			stride:   stride,
			fullW:    w,
			fullH:    h,
			scale:    targetScale,
			backend:  usedBackend,
			frameSeq: frameSeq,
			renderMS: float64(renderDur.Microseconds()) / 1000.0,
		}, nil
	})
	if err != nil {
		return surfacePixelCapture{}, err
	}
	return rawCap.(surfacePixelCapture), nil
}

func (s *Surface) handleCtlPixel(args []string) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("usage: pixel <x> <y>")
	}
	xf, err := strconv.ParseFloat(args[0], 64)
	if err != nil || math.IsNaN(xf) || math.IsInf(xf, 0) {
		return nil, fmt.Errorf("invalid x %q", args[0])
	}
	yf, err := strconv.ParseFloat(args[1], 64)
	if err != nil || math.IsNaN(yf) || math.IsInf(yf, 0) {
		return nil, fmt.Errorf("invalid y %q", args[1])
	}
	x := int(math.Round(xf))
	y := int(math.Round(yf))

	capRes, err := s.captureSurfacePixels("auto", 0, true)
	if err != nil {
		return nil, fmt.Errorf("pixel: %w", err)
	}
	var planPtr *scene.FramePlan
	if capRes.hasPlan {
		planPtr = &capRes.plan
	}
	out := ExplainPixel(x, y, planPtr, capRes.rgba, capRes.stride, capRes.fullW, capRes.fullH, capRes.scale)

	_, _ = s.runOnSurface(func() (any, error) {
		if s.hitIndex != nil {
			var regions []hit.Region
			hits := s.hitIndex.HitTestAll(regions, planPtr, s.DIPViewport(), float32(x), float32(y))
			if len(hits) > 0 {
				out.L2HitIDs = make([]uint64, len(hits))
				for i, h := range hits {
					out.L2HitIDs[i] = h.NodeID
				}
			}
		}
		return nil, nil
	})
	return out, nil
}

// ExplainPixel inspects rendered RGBA pixels and covering FramePlan primitives at DIP point (x, y).
func ExplainPixel(x, y int, p *scene.FramePlan, pix []byte, stride, w, h int, scale float32) ctl.ExplainPixelResult {
	if scale <= 0 {
		if p != nil && p.Scale > 0 {
			scale = p.Scale
		} else {
			scale = 1
		}
	}

	var rgba [4]uint8
	px := int(math.Round(float64(x) * float64(scale)))
	py := int(math.Round(float64(y) * float64(scale)))
	if len(pix) > 0 && stride >= 4 && px >= 0 && px < w && py >= 0 && py < h {
		off := py*stride + px*4
		if off >= 0 && off+4 <= len(pix) {
			rgba = [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
		}
	}

	res := ctl.ExplainPixelResult{
		X:          x,
		Y:          y,
		RGBA:       rgba,
		Hex:        formatRGBAHex(rgba),
		Primitives: []ctl.PixelPrimHit{},
	}
	if p == nil || len(p.Primitives) == 0 {
		return res
	}

	fx := float64(x)
	fy := float64(y)
	earlyZSet := BuildEarlyZSet(p)

	visitPrim := func(idx int) {
		if idx < 0 || idx >= len(p.Primitives) {
			return
		}
		pr := p.Primitives[idx]
		layer := scene.LayerGPU{
			Transform: scene.IdentityTransform(),
			Opacity:   1,
			Flags:     scene.LayerGPUFlagVisible,
		}
		if int(pr.LayerID) < len(p.Layers) {
			layer = p.Layers[pr.LayerID]
		}
		if !layer.Visible() || layer.Opacity <= 0 {
			return
		}
		lb := pr.LocalBounds()
		if lb.W <= 0 || lb.H <= 0 {
			return
		}
		wb := scene.TransformRect(layer.Transform, lb)
		if wb.W <= 0 || wb.H <= 0 {
			return
		}
		if fx < wb.X || fx >= wb.X+wb.W || fy < wb.Y || fy >= wb.Y+wb.H {
			return
		}

		res.Primitives = append(res.Primitives, ctl.PixelPrimHit{
			Index:   idx,
			Kind:    PrimKindName(pr.Kind),
			LayerID: uint32(pr.LayerID),
			Bounds: ctl.Rect{
				X: float32(wb.X),
				Y: float32(wb.Y),
				W: float32(wb.W),
				H: float32(wb.H),
			},
			Opacity:  layer.Opacity,
			EarlyZ:   earlyZSet[uint32(idx)],
			Clipped:  isPointClipped(fx, fy, layer, p.Clips),
			ColorHex: PrimColorHex(pr, p),
		})
	}

	if len(p.Batches) > 0 {
		for _, b := range p.Batches {
			start := int(b.Range.Start)
			end := min(start+int(b.Range.Count), len(p.Primitives))
			for idx := max(start, 0); idx < end; idx++ {
				visitPrim(idx)
			}
		}
	} else {
		for idx := range p.Primitives {
			visitPrim(idx)
		}
	}

	return res
}

// PrimKindName returns the human-readable name of a scene primitive kind.
func PrimKindName(k scene.PrimitiveKind) string {
	switch k {
	case scene.PrimRect:
		return "rect"
	case scene.PrimGlyph:
		return "glyph"
	case scene.PrimImage:
		return "image"
	case scene.PrimShadow:
		return "shadow"
	case scene.PrimBackdropBlur:
		return "backdrop_blur"
	case scene.PrimClipMask:
		return "clip_mask"
	case scene.PrimDecoration:
		return "decoration"
	case scene.PrimCurve:
		return "curve"
	case scene.PrimCustom:
		return "custom"
	default:
		return fmt.Sprintf("prim_%d", k)
	}
}

// BuildEarlyZSet returns the set of primitive indices included in EarlyZBatches.
func BuildEarlyZSet(p *scene.FramePlan) map[uint32]bool {
	if p == nil || len(p.EarlyZBatches) == 0 {
		return nil
	}
	earlyZSet := make(map[uint32]bool, len(p.EarlyZBatches)*4)
	for _, eb := range p.EarlyZBatches {
		end := min(eb.Range.Start+eb.Range.Count, uint32(len(p.Primitives)))
		for idx := eb.Range.Start; idx < end; idx++ {
			earlyZSet[idx] = true
		}
	}
	return earlyZSet
}

func isPointClipped(x, y float64, layer scene.LayerGPU, clips []scene.ClipNodeGPU) bool {
	if layer.ClipTier() != scene.ClipNone && layer.ClipBounds[2] > 0 && layer.ClipBounds[3] > 0 {
		cx, cy := float64(layer.ClipBounds[0]), float64(layer.ClipBounds[1])
		cw, ch := float64(layer.ClipBounds[2]), float64(layer.ClipBounds[3])
		if x < cx || x >= cx+cw || y < cy || y >= cy+ch {
			return true
		}
	}
	if layer.HasClipChain() && len(clips) > 0 {
		idx := layer.ClipAux
		for step := 0; step < 8 && idx != scene.ClipNodeNone && int(idx) < len(clips); step++ {
			cn := clips[idx]
			if cn.Bounds[2] > 0 && cn.Bounds[3] > 0 {
				lx := float64(cn.InvXform[0])*x + float64(cn.InvXform[2])*y + float64(cn.InvXform[4])
				ly := float64(cn.InvXform[1])*x + float64(cn.InvXform[3])*y + float64(cn.InvXform[5])
				bx, by := float64(cn.Bounds[0]), float64(cn.Bounds[1])
				bw, bh := float64(cn.Bounds[2]), float64(cn.Bounds[3])
				if lx < bx || lx >= bx+bw || ly < by || ly >= by+bh {
					return true
				}
			}
			idx = cn.ParentIndex
		}
	}
	return false
}

// PrimColorHex formats the primary RGBA hex color of a scene primitive, if inline or parameterized.
func PrimColorHex(pr scene.Primitive, p *scene.FramePlan) string {
	switch {
	case pr.Flags&scene.PrimFlagInlineColor != 0:
		c := pr.InlineColor
		return formatRGBAHex([4]uint8{
			uint8(c),
			uint8(c >> 8),
			uint8(c >> 16),
			uint8(c >> 24),
		})
	case pr.ParamID != 0 && int(pr.ParamID) < len(p.Params):
		return formatFloatRGBAHex(p.Params[pr.ParamID].Color)
	case pr.Flags&scene.PrimFlagGradient != 0 && pr.AuxID != 0 && int(pr.AuxID) < len(p.Brushes):
		return formatFloatRGBAHex(p.Brushes[pr.AuxID].Color0)
	default:
		return ""
	}
}

func formatFloatRGBAHex(c [4]float32) string {
	return formatRGBAHex([4]uint8{
		floatToU8(c[0]),
		floatToU8(c[1]),
		floatToU8(c[2]),
		floatToU8(c[3]),
	})
}

func floatToU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255))
}

func formatRGBAHex(rgba [4]uint8) string {
	return fmt.Sprintf("#%02X%02X%02X%02X", rgba[0], rgba[1], rgba[2], rgba[3])
}
