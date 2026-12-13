package host

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
	igpu "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

type hostScreenshotCapture struct {
	rgba   []byte
	stride int
	fullW  int
	fullH  int
	scale  float32
	backend string
	seq    uint64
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

	capData, capErr := b.h.captureScreenshotPixels(req.Backend)
	if capErr != nil {
		return nil, capErr
	}

	var cropPtr *[4]float32
	if req.Crop != nil {
		c := [4]float32{req.Crop.X, req.Crop.Y, req.Crop.W, req.Crop.H}
		cropPtr = &c
	}
	var nodeCrop *igpu.CropRect
	if nodeBounds != nil {
		nodeCrop = &igpu.CropRect{X: nodeBounds.X, Y: nodeBounds.Y, W: nodeBounds.W, H: nodeBounds.H}
	}
	cropPx, clampedCrop, err := igpu.ResolveCropRect(igpu.CropRequest{
		NodeID: req.NodeID,
		Pad:    req.Pad,
		Crop:   cropPtr,
		CropPx: req.CropPx,
	}, capData.fullW, capData.fullH, capData.scale, nodeCrop)
	if err != nil {
		return nil, err
	}

	pngBytes, shaHex, encDur, err := igpu.EncodeScreenshotPNG(capData.rgba, capData.stride, capData.fullW, capData.fullH, cropPx)
	if err != nil {
		return nil, err
	}

	outPath := strings.TrimSpace(req.Out)
	if outPath != "" {
		if err := igpu.WriteScreenshotFile(outPath, pngBytes); err != nil {
			return nil, err
		}
	}

	res := ctl.ScreenshotResult{
		Path:       outPath,
		Bytes:      len(pngBytes),
		SHA256:     shaHex,
		Width:      cropPx.Dx(),
		Height:     cropPx.Dy(),
		FullWidth:  capData.fullW,
		FullHeight: capData.fullH,
		Scale:      capData.scale,
		Backend:    capData.backend,
		Format:     "png",
		FrameSeq:   capData.seq,
		NodeID:     req.NodeID,
		EncodeMS:   float64(encDur) / float64(time.Millisecond),
	}
	if clampedCrop != nil {
		res.Crop = &ctl.Rect{X: clampedCrop.X, Y: clampedCrop.Y, W: clampedCrop.W, H: clampedCrop.H}
	}
	if req.Inline {
		res.PNGBase64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	return res, nil
}

func (h *Host) captureScreenshotPixels(reqBackend string) (hostScreenshotCapture, error) {
	type mainSnap struct {
		direct   hostScreenshotCapture
		hasPix   bool
		hasPkt   bool
		pkt      proto.FramePacket
		res      gpu.Resources
	}
	snap, ok := runOnMainResult(h, func() mainSnap {
		var out mainSnap
		backend := "software"
		if h.renderer != nil {
			switch h.renderer.Caps().Backend {
			case gpu.BackendMetal:
				backend = "metal"
			case gpu.BackendVulkan:
				backend = "vulkan"
			case gpu.BackendD3D12:
				backend = "d3d12"
			}
		}
		if len(h.lastPix) > 0 && h.lastW > 0 && h.lastH > 0 && len(h.lastPix) >= (h.lastH-1)*max(h.lastStride, h.lastW*4)+h.lastW*4 {
			out.hasPix = true
			out.direct = hostScreenshotCapture{
				rgba:    append([]byte(nil), h.lastPix...),
				stride:  max(h.lastStride, h.lastW*4),
				fullW:   h.lastW,
				fullH:   h.lastH,
				scale:   posScale(h.lastScale),
				backend: backend,
				seq:     h.curPkt.Header.FrameSeq,
			}
			return out
		}
		if h.hasPkt {
			out.hasPkt = true
			deepCopyFramePacket(&out.pkt, &h.curPkt)
			out.res = h.cloneResourcesOnMain()
		}
		return out
	})
	if !ok {
		return hostScreenshotCapture{}, errors.New("screenshot: main thread timed out")
	}
	if snap.hasPix {
		return snap.direct, nil
	}
	if snap.res.Textures != nil {
		defer snap.res.Textures.Close()
	}
	if !snap.hasPkt {
		return hostScreenshotCapture{}, errors.New("screenshot: no frame rendered yet")
	}

	// Render offscreen strictly off the OS main thread on cloned resources and reclaim transient framebuffers.
	defer func() {
		runtime.GC()
		debug.FreeOSMemory()
	}()
	sc := posScale(snap.pkt.Scene.Scale)
	pw := max(int(math.Ceil(float64(snap.pkt.Scene.LayoutWidth*sc))), 1)
	ph := max(int(math.Ceil(float64(snap.pkt.Scene.LayoutHeight*sc))), 1)
	vp := geom.RectF{W: float64(snap.pkt.Scene.LayoutWidth), H: float64(snap.pkt.Scene.LayoutHeight)}
	snap.pkt.Scene.DirtyRects = snap.pkt.Scene.DirtyRects[:0]

	want := strings.ToLower(strings.TrimSpace(reqBackend))
	switch want {
	case "metal", "vulkan", "vk", "d3d12", "gpu", "auto":
		if r, err := rt.NewOffscreenRenderer(want, pw, ph, sc); err == nil && r != nil {
			defer r.Destroy()
			var plan gpu.RDGPlan
			var rdg gpu.RDGCompiler
			rdg.Compile(&snap.pkt.Scene, r.Caps(), scene.CullCPU, vp, &plan)
			if _, err := r.Render(&snap.pkt.Scene, &plan, snap.res); err == nil {
				_ = r.Present()
				if rr, ok := r.(gpu.ReadbackRenderer); ok {
					buf := make([]byte, pw*ph*4)
					if st, rw, rh, readOK := rr.Readback(buf); readOK {
						return hostScreenshotCapture{
							rgba:    buf,
							stride:  st,
							fullW:   rw,
							fullH:   rh,
							scale:   sc,
							backend: backendKindName(r.Caps().Backend),
							seq:     snap.pkt.Header.FrameSeq,
						}, nil
					}
				}
			}
		}
	}

	sr, err := rt.NewOffscreenRenderer("software", pw, ph, sc)
	if err != nil || sr == nil {
		return hostScreenshotCapture{}, fmt.Errorf("screenshot: software renderer unavailable: %w", err)
	}
	defer sr.Destroy()
	var plan gpu.RDGPlan
	var rdg gpu.RDGCompiler
	rdg.Compile(&snap.pkt.Scene, sr.Caps(), scene.CullCPU, vp, &plan)
	if _, err := sr.Render(&snap.pkt.Scene, &plan, snap.res); err != nil {
		return hostScreenshotCapture{}, err
	}
	rr, ok := sr.(gpu.ReadbackRenderer)
	if !ok {
		return hostScreenshotCapture{}, errors.New("screenshot: software readback unsupported")
	}
	buf := make([]byte, pw*ph*4)
	st, rw, rh, readOK := rr.Readback(buf)
	if !readOK {
		return hostScreenshotCapture{}, errors.New("screenshot: software readback failed")
	}
	return hostScreenshotCapture{
		rgba:    buf,
		stride:  st,
		fullW:   rw,
		fullH:   rh,
		scale:   sc,
		backend: "software",
		seq:     snap.pkt.Header.FrameSeq,
	}, nil
}

func posScale(s float32) float32 {
	if s <= 0 {
		return 1
	}
	return s
}

var _ = image.Rect
var _ = time.Now
