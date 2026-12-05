package host

import (
	"errors"
	"fmt"
	"math"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	igpu "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/rt/probe/ctl"
)

const maxIntegrityIssues = 32

func appendIntegrityIssue(issues []string, msg string) []string {
	if len(issues) >= maxIntegrityIssues {
		return issues
	}
	return append(issues, msg)
}

func isFiniteFloat(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

// checkFramePlanIntegrity validates slab/batch/indirect/layer/atlas references in p
// so malformed or out-of-sync GPU frame plans are flagged deterministically.
func checkFramePlanIntegrity(p *scene.FramePlan, res gpu.Resources) []string {
	if p == nil {
		return []string{"nil FramePlan"}
	}
	var issues []string
	nPrims := len(p.Primitives)
	nLayers := len(p.Layers)
	nParams := len(p.Params)

	for i, lg := range p.Layers {
		for j, v := range lg.Transform {
			if !isFiniteFloat(v) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("layer[%d] non-finite transform[%d]=%v", i, j, v))
				break
			}
		}
		if !isFiniteFloat(lg.Opacity) {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("layer[%d] non-finite opacity=%v", i, lg.Opacity))
		}
	}

	for i := range p.Primitives {
		pr := p.Primitives[i]
		for j, v := range pr.Bounds {
			if !isFiniteFloat(v) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("prim[%d] non-finite bounds[%d]=%v", i, j, v))
				break
			}
		}
		if nLayers > 0 && int(pr.LayerID) >= nLayers {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("prim[%d] layer_id %d >= layers %d", i, pr.LayerID, nLayers))
		}
		if pr.ParamID != 0 && int(pr.ParamID) >= nParams {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("prim[%d] param_id %d >= params %d", i, pr.ParamID, nParams))
		}
		if pr.ExtraParamID != 0 && int(pr.ExtraParamID) >= nParams {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("prim[%d] extra_param_id %d >= params %d", i, pr.ExtraParamID, nParams))
		}
	}

	for i, bt := range p.Batches {
		if uint64(bt.Range.Start)+uint64(bt.Range.Count) > uint64(nPrims) {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("batch[%d] range (%d+%d) exceeds prims %d", i, bt.Range.Start, bt.Range.Count, nPrims))
		}
		if nLayers > 0 && int(bt.LayerID) >= nLayers {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("batch[%d] layer_id %d >= layers %d", i, bt.LayerID, nLayers))
		}
		switch bt.Shader {
		case scene.ShaderGlyphMask:
			if bt.AtlasKind == scene.AtlasMask && (res.MaskAtlas == nil || res.MaskAtlas.Page(bt.AtlasPage) == nil) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("batch[%d] missing MaskAtlas page %d", i, bt.AtlasPage))
			}
		case scene.ShaderGlyphColor:
			if res.ColorAtlas == nil || res.ColorAtlas.Page(bt.AtlasPage) == nil {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("batch[%d] missing ColorAtlas page %d", i, bt.AtlasPage))
			}
		}
	}

	nIndices := len(p.PrimIndices)
	for i, g := range p.IndirectGroups {
		if uint64(g.Start)+uint64(g.Count) > uint64(nIndices) {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("indirect_group[%d] range (%d+%d) exceeds prim_indices %d", i, g.Start, g.Count, nIndices))
		}
	}
	for i, pid := range p.PrimIndices {
		if int(pid) >= nPrims {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("prim_indices[%d]=%d exceeds prims %d", i, pid, nPrims))
		}
	}
	return issues
}

func renderOffscreenReadback(pref string, plan *scene.FramePlan, res gpu.Resources, w, h int, scale float32) ([]byte, int, error) {
	r, err := igpu.OpenOffscreen(pref, w, h, scale)
	if err != nil {
		return nil, 0, err
	}
	defer r.Destroy()
	if _, err := r.Render(plan, res); err != nil {
		return nil, 0, err
	}
	rr, ok := r.(gpu.ReadbackRenderer)
	if !ok {
		return nil, 0, fmt.Errorf("%q renderer lacks ReadbackRenderer", pref)
	}
	buf := make([]byte, w*h*4)
	stride, rw, rh, ok := rr.Readback(buf)
	if !ok || rw != w || rh != h || stride < w*4 {
		return nil, 0, fmt.Errorf("readback %q failed (%dx%d stride=%d ok=%v)", pref, rw, rh, stride, ok)
	}
	return buf, stride, nil
}

func (b *ctlBridge) handleAuditParity(args []string, _ string) (any, error) {
	if len(args) > 0 {
		return nil, errors.New("usage: audit-parity")
	}
	if b == nil || b.h == nil {
		return nil, errors.New("audit-parity: host unavailable")
	}

	var res ctl.AuditParityResult
	var snap scene.FramePlan
	var appRes gpu.Resources
	var hasFrame bool
	var targetPref string

	ok := b.h.runOnMainSafe(func() {
		res.UnrenderedOverwrites = b.h.unrenderedOverwrites.Load()
		res.DrawableDeferrals = b.h.drawableDeferrals.Load()
		res.RenderErrors = b.h.renderErrors.Load()
		res.SlabSyncRecoveries = b.h.slabSyncRecoveries.Load()

		targetPref = b.h.cfg.GPUPref
		if b.h.renderer != nil {
			targetPref = b.h.renderer.Caps().Backend.String()
		}
		if targetPref == "" {
			targetPref = "software"
		}
		res.Backend = targetPref

		hasFrame = b.h.hasAppFrame.Load()
		if !hasFrame {
			return
		}

		deepCopyFramePlan(&snap, &b.h.appPlan)
		markFullSyncPlan(&snap)
		appRes = b.h.appRes

		w, h := snap.Viewport.Dx(), snap.Viewport.Dy()
		res.Viewport = [2]int{w, h}
		res.Scale = snap.Scale
		res.IntegrityIssues = checkFramePlanIntegrity(&snap, appRes)

		if len(res.IntegrityIssues) == 0 && w > 0 && h > 0 {
			scale := snap.Scale
			if scale <= 0 {
				scale = 1
			}
			swPix, swStride, swErr := renderOffscreenReadback("software", &snap, appRes, w, h, scale)
			if swErr != nil {
				res.Note = fmt.Sprintf("software parity skipped: %v", swErr)
				return
			}
			if targetPref == "software" {
				res.PixelChecked = true
				res.TotalPixels = w * h
				return
			}
			gotPix, gotStride, gotErr := renderOffscreenReadback(targetPref, &snap, appRes, w, h, scale)
			if gotErr != nil {
				res.Note = fmt.Sprintf("%s offscreen parity skipped: %v", targetPref, gotErr)
				return
			}

			res.PixelChecked = true
			res.TotalPixels = w * h
			firstSet := false
			for y := range h {
				gotRow := y * gotStride
				swRow := y * swStride
				for x := range w {
					gi := gotRow + x*4
					si := swRow + x*4
					pixMax := 0
					for c := range 4 {
						d := int(gotPix[gi+c]) - int(swPix[si+c])
						if d < 0 {
							d = -d
						}
						if d > pixMax {
							pixMax = d
						}
					}
					if pixMax > res.MaxDelta {
						res.MaxDelta = pixMax
					}
					if pixMax > 2 {
						res.MismatchPixels++
						if !firstSet {
							firstSet = true
							res.FirstMismatchXY = [2]int{x, y}
							res.GotRGBA = [4]uint8(gotPix[gi : gi+4])
							res.WantRGBA = [4]uint8(swPix[si : si+4])
						}
					}
				}
			}
			if res.TotalPixels > 0 {
				res.MismatchPct = float64(res.MismatchPixels) * 100.0 / float64(res.TotalPixels)
			}
		}
	})
	if !ok {
		return nil, errors.New("audit-parity: host main loop unavailable")
	}

	if !hasFrame && res.Note == "" {
		res.Note = "no app frame rendered yet"
	}
	res.OK = len(res.IntegrityIssues) == 0 && res.RenderErrors == 0 && (!res.PixelChecked || res.MaxDelta <= 2)
	return res, nil
}
