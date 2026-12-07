package host

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	gpuBackend "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type hostScreenshotCapture struct {
	rgba     []byte
	stride   int
	fullW    int
	fullH    int
	scale    float32
	backend  string
	frameSeq uint64
	renderMS float64
}

func (b *ctlBridge) resolveUpstreamNodeBounds(nodeID uint64) (ctl.Rect, error) {
	if !b.hasUpstream() {
		return ctl.Rect{}, errors.New("screenshot: upstream tree unavailable for node crop")
	}
	resp, err := b.upstreamCommand("tree")
	if err != nil {
		return ctl.Rect{}, fmt.Errorf("screenshot: query tree: %w", err)
	}
	if !resp.OK {
		if resp.Error != "" {
			return ctl.Rect{}, fmt.Errorf("screenshot: tree error: %s", resp.Error)
		}
		return ctl.Rect{}, errors.New("screenshot: tree query failed")
	}
	var nodes []struct {
		ID     uint64 `json:"id"`
		Bounds struct {
			X float32 `json:"x"`
			Y float32 `json:"y"`
			W float32 `json:"w"`
			H float32 `json:"h"`
		} `json:"bounds"`
	}
	if err := json.Unmarshal(resp.Data, &nodes); err != nil {
		return ctl.Rect{}, fmt.Errorf("screenshot: decode tree: %w", err)
	}
	for _, n := range nodes {
		if n.ID == nodeID {
			return ctl.Rect{X: n.Bounds.X, Y: n.Bounds.Y, W: n.Bounds.W, H: n.Bounds.H}, nil
		}
	}
	return ctl.Rect{}, fmt.Errorf("screenshot: node %d not found", nodeID)
}

func (b *ctlBridge) handleScreenshot(args []string, rawArgs string) (any, error) {
	if b == nil || b.h == nil {
		return nil, errors.New("screenshot: host unavailable")
	}
	req, err := ctl.ParseScreenshotArgs(args, rawArgs)
	if err != nil {
		return nil, err
	}

	var nodeBounds *ctl.Rect
	if req.NodeID > 0 {
		rect, nerr := b.resolveUpstreamNodeBounds(req.NodeID)
		if nerr != nil {
			return nil, nerr
		}
		nodeBounds = &rect
	}

	var (
		capData hostScreenshotCapture
		capErr  error
	)
	ran := b.h.runOnMainSafe(func() {
		if !b.h.hasAppFrame.Load() {
			capErr = errors.New("screenshot: no app frame rendered yet")
			return
		}

		var snap scene.FramePlan
		deepCopyFramePlan(&snap, &b.h.appPlan)
		markFullSyncPlan(&snap)
		appRes := b.h.appRes

		w, h := snap.Viewport.Dx(), snap.Viewport.Dy()
		if w <= 0 || h <= 0 {
			dw, dh, ds := b.h.currentSurfaceSize()
			if ds <= 0 {
				ds = 1
			}
			w = max(int(math.Round(dw*ds)), 1)
			h = max(int(math.Round(dh*ds)), 1)
			if snap.Scale <= 0 {
				snap.Scale = float32(ds)
			}
			snap.Viewport = image.Rect(0, 0, w, h)
			snap.DamageRects = []image.Rectangle{snap.Viewport}
			snap.DamageUnion = snap.Viewport
		}
		sc := snap.Scale
		if sc <= 0 {
			_, _, ds := b.h.currentSurfaceSize()
			if ds <= 0 {
				ds = 1
			}
			sc = float32(ds)
			snap.Scale = sc
		}
		targetScale := sc
		if req.Scale > 0 && req.Scale != sc {
			targetScale = req.Scale
			w = max(int(float64(w)*float64(targetScale)/float64(sc)+0.5), 1)
			h = max(int(float64(h)*float64(targetScale)/float64(sc)+0.5), 1)
			snap.Scale = targetScale
			snap.Viewport = image.Rect(0, 0, w, h)
			snap.DamageRects = []image.Rectangle{snap.Viewport}
			snap.DamageUnion = snap.Viewport
		}
		frameSeq := b.h.hostFrameSeq.Load()
		wantAuto := req.Backend == "" || strings.EqualFold(req.Backend, "auto")

		// Fast path: direct readback when live renderer supports it (software/offscreen host)
		// and requested scale matches.
		if wantAuto && targetScale == sc && b.h.renderer != nil {
			t0 := time.Now()
			if pix, stride, ok := gpuBackend.ReadbackDirect(b.h.renderer, w, h); ok {
				capData = hostScreenshotCapture{
					rgba:     pix,
					stride:   stride,
					fullW:    w,
					fullH:    h,
					scale:    targetScale,
					backend:  b.h.renderer.Caps().Backend.String(),
					frameSeq: frameSeq,
					renderMS: float64(time.Since(t0).Microseconds()) / 1000.0,
				}
				return
			}
		}

		pref := strings.TrimSpace(req.Backend)
		if wantAuto {
			if b.h.renderer != nil {
				pref = b.h.renderer.Caps().Backend.String()
			} else if b.h.cfg.GPUPref != "" {
				pref = b.h.cfg.GPUPref
			}
		}

		if b.h.captureCache == nil {
			b.h.captureCache = &gpuBackend.CaptureCache{}
		}
		rgba, stride, usedBackend, renderDur, err := b.h.captureCache.CapturePlan(pref, &snap, appRes, w, h, targetScale)
		if err != nil && wantAuto && pref != "" && pref != "auto" && pref != "software" {
			rgba, stride, usedBackend, renderDur, err = b.h.captureCache.CapturePlan("software", &snap, appRes, w, h, targetScale)
		}
		if err != nil {
			capErr = err
			return
		}
		capData = hostScreenshotCapture{
			rgba:     rgba,
			stride:   stride,
			fullW:    w,
			fullH:    h,
			scale:    targetScale,
			backend:  usedBackend,
			frameSeq: frameSeq,
			renderMS: float64(renderDur.Microseconds()) / 1000.0,
		}
	})
	if !ran {
		return nil, errors.New("screenshot: host main loop unavailable")
	}
	if capErr != nil {
		return nil, capErr
	}

	// Un-premultiply, crop, PNG encode, hash, and write disk output OFF the host main thread.
	var cropArr *[4]float32
	if req.Crop != nil {
		arr := [4]float32{req.Crop.X, req.Crop.Y, req.Crop.W, req.Crop.H}
		cropArr = &arr
	}
	var nb *gpuBackend.CropRect
	if nodeBounds != nil {
		nb = &gpuBackend.CropRect{X: nodeBounds.X, Y: nodeBounds.Y, W: nodeBounds.W, H: nodeBounds.H}
	}
	cropPx, cropDIPRect, err := gpuBackend.ResolveCropRect(gpuBackend.CropRequest{
		NodeID: req.NodeID,
		Pad:    req.Pad,
		Crop:   cropArr,
		CropPx: req.CropPx,
	}, capData.fullW, capData.fullH, capData.scale, nb)
	if err != nil {
		return nil, err
	}
	var cropDIP *ctl.Rect
	if cropDIPRect != nil {
		cropDIP = &ctl.Rect{X: cropDIPRect.X, Y: cropDIPRect.Y, W: cropDIPRect.W, H: cropDIPRect.H}
	}
	pngBytes, shaHex, encodeDur, err := gpuBackend.EncodeScreenshotPNG(capData.rgba, capData.stride, capData.fullW, capData.fullH, cropPx)
	if err != nil {
		return nil, err
	}
	if req.Out != "" {
		if err := gpuBackend.WriteScreenshotFile(req.Out, pngBytes); err != nil {
			return nil, err
		}
	}

	res := ctl.ScreenshotResult{
		Path:       req.Out,
		Width:      cropPx.Dx(),
		Height:     cropPx.Dy(),
		FullWidth:  capData.fullW,
		FullHeight: capData.fullH,
		Scale:      capData.scale,
		Backend:    capData.backend,
		Format:     "png",
		Bytes:      len(pngBytes),
		SHA256:     shaHex,
		FrameSeq:   capData.frameSeq,
		NodeID:     req.NodeID,
		Crop:       cropDIP,
		RenderMS:   capData.renderMS,
		EncodeMS:   float64(encodeDur.Microseconds()) / 1000.0,
	}
	if req.Inline || req.Out == "" {
		if len(pngBytes) > gpuBackend.MaxInlinePNGBytes {
			return nil, fmt.Errorf("screenshot: inline PNG %d bytes exceeds %d limit; pass out=<path>", len(pngBytes), gpuBackend.MaxInlinePNGBytes)
		}
		res.PNGBase64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	return res, nil
}
