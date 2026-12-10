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

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	igpu "github.com/ekesti/etch/internal/gpu"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/rt/probe/ctl"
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

	var (
		capData hostScreenshotCapture
		capErr  error
	)
	if !b.h.runOnMainSafe(func() {
		capData, capErr = b.h.captureScreenshotPixels()
	}) {
		return nil, errors.New("screenshot: main thread timed out")
	}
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

func (h *Host) captureScreenshotPixels() (hostScreenshotCapture, error) {
	h.mu.Lock()
	hasPkt := h.hasPkt
	var pkt proto.FramePacket
	if hasPkt {
		deepCopyFramePacket(&pkt, &h.curPkt)
	}
	pix := append([]byte(nil), h.lastPix...)
	stride, w, ht, scale := h.lastStride, h.lastW, h.lastH, h.lastScale
	res := h.res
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
	h.mu.Unlock()

	if len(pix) > 0 && w > 0 && ht > 0 && len(pix) >= (ht-1)*max(stride, w*4)+w*4 {
		return hostScreenshotCapture{
			rgba:    pix,
			stride:  max(stride, w*4),
			fullW:   w,
			fullH:   ht,
			scale:   posScale(scale),
			backend: backend,
			seq:     pkt.Header.FrameSeq,
		}, nil
	}
	if !hasPkt {
		return hostScreenshotCapture{}, errors.New("screenshot: no frame rendered yet")
	}

	sc := posScale(pkt.Scene.Scale)
	pw := max(int(math.Ceil(float64(pkt.Scene.LayoutWidth*sc))), 1)
	ph := max(int(math.Ceil(float64(pkt.Scene.LayoutHeight*sc))), 1)
	sr := software.NewRenderer(pw, ph, sc)
	defer sr.Destroy()
	var plan gpu.RDGPlan
	var rdg gpu.RDGCompiler
	rdg.Compile(&pkt.Scene, sr.Caps(), scene.CullCPU, geom.RectF{W: float64(pkt.Scene.LayoutWidth), H: float64(pkt.Scene.LayoutHeight)}, &plan)
	if _, err := sr.Render(&pkt.Scene, &plan, res); err != nil {
		return hostScreenshotCapture{}, err
	}
	buf := make([]byte, pw*ph*4)
	st, rw, rh, ok := sr.Readback(buf)
	if !ok {
		return hostScreenshotCapture{}, errors.New("screenshot: software readback failed")
	}
	return hostScreenshotCapture{
		rgba:    buf,
		stride:  st,
		fullW:   rw,
		fullH:   rh,
		scale:   sc,
		backend: "software",
		seq:     pkt.Header.FrameSeq,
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
