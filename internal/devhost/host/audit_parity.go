package host

import (
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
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

// CheckSceneIntegrity validates transforms, items, clips, glyphs, spans, and layer ops
// in a materialized GPUScene + RDGPlan.
func CheckSceneIntegrity(sc *scene.GPUScene, plan *gpu.RDGPlan) []string {
	if sc == nil {
		return []string{"nil GPUScene"}
	}
	var issues []string
	nXFs := len(sc.Transforms)
	nClips := len(sc.Clips)
	nGlyphs := len(sc.Glyphs)
	nItems := len(sc.Items)
	nSpans := len(sc.Spans)
	nLayerOps := len(sc.LayerOps)

	for i, xf := range sc.Transforms {
		for row := range 3 {
			for col := range 4 {
				if !isFiniteFloat(xf.H[row][col]) {
					issues = appendIntegrityIssue(issues, fmt.Sprintf("transform[%d] non-finite H[%d][%d]", i, row, col))
					row = 3
					break
				}
			}
		}
	}

	for i := range sc.Items {
		it := sc.Items[i]
		for j, g := range it.Geom {
			if !isFiniteFloat(g) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("item[%d] non-finite geom[%d]", i, j))
				break
			}
		}
		xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
		if nXFs > 0 && int(xfIdx) >= nXFs {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("item[%d] xf_idx %d >= transforms %d", i, xfIdx, nXFs))
		}
		if it.ClipIdx >= 0 && int(it.ClipIdx) >= nClips {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("item[%d] clip_idx %d >= clips %d", i, it.ClipIdx, nClips))
		}
		if kind, _, _ := scene.UnpackItemKind(it.Kind); kind == scene.KindGlyphRun {
			start := math.Float32bits(it.Param[0])
			cnt := uint32(math.Round(float64(max(it.Param[1], 0))))
			if uint64(start)+uint64(cnt) > uint64(nGlyphs) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("item[%d] glyph range (%d+%d) exceeds glyphs %d", i, start, cnt, nGlyphs))
			}
		}
	}

	prevNonEmpty := -1
	var prevNonEmptyEnd uint64
	for i, sp := range sc.Spans {
		spEnd := uint64(sp.FirstItem) + uint64(sp.ItemCount)
		if spEnd > uint64(nItems) {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("span[%d] range (%d+%d) exceeds items %d", i, sp.FirstItem, sp.ItemCount, nItems))
		}
		if sp.LayerOpIdx >= 0 && int(sp.LayerOpIdx) >= nLayerOps {
			issues = appendIntegrityIssue(issues, fmt.Sprintf("span[%d] layer_op_idx %d >= layer_ops %d", i, sp.LayerOpIdx, nLayerOps))
		}
		if sp.ItemCount > 0 {
			if prevNonEmpty >= 0 && uint64(sp.FirstItem) < prevNonEmptyEnd {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("span[%d] range [%d,%d) overlaps span[%d] ending at %d", i, sp.FirstItem, spEnd, prevNonEmpty, prevNonEmptyEnd))
			}
			if i+1 < nSpans && sc.Spans[i+1].ItemCount == 0 && sc.Spans[i+1].FirstItem > 0 && spEnd > uint64(sc.Spans[i+1].FirstItem) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("span[%d] range [%d,%d) overlaps span[%d] first_item %d", i, sp.FirstItem, spEnd, i+1, sc.Spans[i+1].FirstItem))
			}
			prevNonEmpty = i
			prevNonEmptyEnd = spEnd
		}
	}
	if plan != nil {
		for i, p := range plan.Passes {
			if p.Kind == gpu.RDGPassMainRender && uint64(p.SpanStart)+uint64(p.SpanCount) > uint64(nSpans) && nSpans > 0 {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("pass[%d] span range (%d+%d) exceeds spans %d", i, p.SpanStart, p.SpanCount, nSpans))
			}
			if p.TargetIdx >= 0 && int(p.TargetIdx) >= len(plan.Targets) {
				issues = appendIntegrityIssue(issues, fmt.Sprintf("pass[%d] target_idx %d >= targets %d", i, p.TargetIdx, len(plan.Targets)))
			}
		}
	}
	return issues
}

func (b *ctlBridge) handleAuditParity(_ []string, _ string) (any, error) {
	if b == nil || b.h == nil {
		return ctl.AuditParityResult{OK: false, Note: "host unavailable"}, nil
	}
	type paritySnap struct {
		hasPkt           bool
		pkt              proto.FramePacket
		liveIssues       []string
		res              gpu.Resources
		gpuPref          string
		resolvedBackend  string
		ovw, defs, rerrs uint64
	}
	snap, ran := runOnMainResult(b.h, func() paritySnap {
		var out paritySnap
		if b.h.hasPkt {
			out.hasPkt = true
			deepCopyFramePacket(&out.pkt, &b.h.curPkt)
			liveSc := &b.h.curPkt.Scene
			if b.h.lastRenderedComposite && len(b.h.compositeScene.Spans) > 0 {
				liveSc = &b.h.compositeScene
			}
			out.liveIssues = CheckSceneIntegrity(liveSc, &b.h.rdgPlan)
		}
		out.res = b.h.cloneResourcesOnMain()
		out.gpuPref = strings.ToLower(strings.TrimSpace(b.h.cfg.GPUPref))
		out.resolvedBackend = b.h.resolvedBackendNameOnMain()
		out.ovw = b.h.unrenderedOverwrites.Load()
		out.defs = b.h.drawableDeferrals.Load()
		out.rerrs = b.h.renderErrors.Load()
		return out
	})
	if !ran {
		return ctl.AuditParityResult{OK: false, Note: "audit parity: main thread timed out"}, nil
	}
	if snap.res.Textures != nil {
		defer snap.res.Textures.Close()
	}

	targetBackend := resolveParityBackendName(snap.resolvedBackend, snap.gpuPref)
	out := ctl.AuditParityResult{
		Backend:              targetBackend,
		UnrenderedOverwrites: snap.ovw,
		DrawableDeferrals:    snap.defs,
		RenderErrors:         snap.rerrs,
	}
	if !snap.hasPkt {
		out.Note = "no rendered frame available"
		out.OK = snap.ovw == 0 && snap.rerrs == 0
		return out, nil
	}

	sc := &snap.pkt.Scene
	scale := posScale(sc.Scale)
	pw := max(int(math.Ceil(float64(sc.LayoutWidth*scale))), 1)
	ph := max(int(math.Ceil(float64(sc.LayoutHeight*scale))), 1)
	out.Viewport = [2]int{pw, ph}
	out.Scale = scale
	out.IntegrityIssues = append(out.IntegrityIssues, snap.liveIssues...)

	if snap.gpuPref == "software" || snap.gpuPref == "sw" || targetBackend == "software" {
		out.Backend = "software"
		out.Note = "software backend active; pixel oracle diff skipped"
		out.OK = len(out.IntegrityIssues) == 0 && snap.ovw == 0 && snap.rerrs == 0
		return out, nil
	}

	// LIFO: FreeOSMemory runs after offscreen renderers and cloned resources release.
	defer func() {
		runtime.GC()
		debug.FreeOSMemory()
	}()

	mr, err := rt.NewOffscreenRenderer(targetBackend, pw, ph, scale)
	if err != nil {
		out.Note = fmt.Sprintf("%s offscreen unavailable (%v); integrity only", targetBackend, err)
		out.OK = len(out.IntegrityIssues) == 0 && snap.ovw == 0 && snap.rerrs == 0
		return out, nil
	}
	defer mr.Destroy()
	if got := gpuBackendLabel(mr.Caps().Backend); got != "" {
		out.Backend = got
	}

	sr, err := rt.NewOffscreenRenderer("software", pw, ph, scale)
	if err != nil {
		out.Note = fmt.Sprintf("software oracle unavailable (%v); integrity only", err)
		out.OK = len(out.IntegrityIssues) == 0 && snap.ovw == 0 && snap.rerrs == 0
		return out, nil
	}
	defer sr.Destroy()

	vp := geom.RectF{W: float64(sc.LayoutWidth), H: float64(sc.LayoutHeight)}
	var rdg gpu.RDGCompiler
	var mPlan, sPlan gpu.RDGPlan
	sc.DirtyRects = sc.DirtyRects[:0]
	rdg.Compile(sc, mr.Caps(), scene.CullCPU, vp, &mPlan)
	rdg.Compile(sc, sr.Caps(), scene.CullCPU, vp, &sPlan)
	for _, msg := range CheckSceneIntegrity(sc, &mPlan) {
		out.IntegrityIssues = appendIntegrityIssue(out.IntegrityIssues, msg)
	}

	if _, err := mr.Render(sc, &mPlan, snap.res); err != nil {
		out.Note = fmt.Sprintf("%s render failed: %v", out.Backend, err)
		out.OK = false
		return out, nil
	}
	_ = mr.Present()
	if _, err := sr.Render(sc, &sPlan, snap.res); err != nil {
		out.Note = fmt.Sprintf("software oracle render failed: %v", err)
		out.OK = false
		return out, nil
	}

	mPix := make([]byte, pw*ph*4)
	sPix := make([]byte, pw*ph*4)
	mRR, hasMRR := any(mr).(gpu.ReadbackRenderer)
	var mStride, mw, mh int
	var mOK bool
	if hasMRR {
		mStride, mw, mh, mOK = mRR.Readback(mPix)
	}
	sRR, hasSRR := any(sr).(gpu.ReadbackRenderer)
	var sStride, sw, sh int
	var sOK bool
	if hasSRR {
		sStride, sw, sh, sOK = sRR.Readback(sPix)
	}
	if !mOK || !sOK || mw != sw || mh != sh {
		out.Note = "offscreen readback unavailable"
		out.OK = len(out.IntegrityIssues) == 0 && snap.ovw == 0 && snap.rerrs == 0
		return out, nil
	}

	maxDelta, mismatches, firstX, firstY := 0, 0, 0, 0
	var gotFirst, wantFirst [4]uint8
	for y := range mh {
		mRow := mPix[y*mStride:]
		sRow := sPix[y*sStride:]
		for x := range mw {
			o := x * 4
			md := max(
				absInt(int(mRow[o])-int(sRow[o])),
				absInt(int(mRow[o+1])-int(sRow[o+1])),
				absInt(int(mRow[o+2])-int(sRow[o+2])),
				absInt(int(mRow[o+3])-int(sRow[o+3])),
			)
			if md > maxDelta {
				maxDelta = md
			}
			if md > 3 {
				if mismatches == 0 {
					firstX, firstY = x, y
					gotFirst = [4]uint8{mRow[o], mRow[o+1], mRow[o+2], mRow[o+3]}
					wantFirst = [4]uint8{sRow[o], sRow[o+1], sRow[o+2], sRow[o+3]}
				}
				mismatches++
			}
		}
	}

	total := mw * mh
	out.PixelChecked = true
	out.MaxDelta = maxDelta
	out.MismatchPixels = mismatches
	out.TotalPixels = total
	if total > 0 {
		out.MismatchPct = float64(mismatches) * 100.0 / float64(total)
	}
	if mismatches > 0 {
		out.FirstMismatchXY = [2]int{firstX, firstY}
		out.GotRGBA = gotFirst
		out.WantRGBA = wantFirst
	}
	out.OK = len(out.IntegrityIssues) == 0 && maxDelta <= 3 && out.MismatchPct <= 0.5 && snap.ovw == 0 && snap.rerrs == 0
	return out, nil
}

func resolveParityBackendName(resolved, pref string) string {
	switch resolved {
	case "metal", "vulkan", "d3d12", "software":
		return resolved
	}
	switch pref {
	case "metal", "vulkan", "d3d12", "software":
		return pref
	case "vk":
		return "vulkan"
	case "sw":
		return "software"
	}
	switch runtime.GOOS {
	case "windows":
		return "d3d12"
	case "linux":
		return "vulkan"
	default:
		return "metal"
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
