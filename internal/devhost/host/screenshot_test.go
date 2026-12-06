package host

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/mock"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestHostScreenshotLiveAndNodeCrop(t *testing.T) {
	// Mock upstream ctl server simulating Process B `tree` response.
	upSrv, err := ctl.ListenWithOptions("127.0.0.1:0", nil, ctl.ServerOptions{
		Commands: map[string]ctl.RawCommandHandler{
			"tree": func(_ []string, _ string) (any, error) {
				return []map[string]any{
					{
						"id":   12,
						"kind": "rect",
						"bounds": map[string]any{
							"x": 20, "y": 10, "w": 30, "h": 20,
						},
					},
				}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("upstream ctl.ListenWithOptions: %v", err)
	}
	defer upSrv.Close()

	mockB := mock.New()
	h, err := New(Config{
		Backend:         mockB,
		Addr:            "127.0.0.1:0",
		CtlAddr:         "127.0.0.1:0",
		UpstreamCtlAddr: upSrv.Addr(),
		GPUPref:         "software",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	hostErrCh := make(chan error, 1)
	go func() { hostErrCh <- h.Run() }()
	defer func() {
		h.Quit()
		<-hostErrCh
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !h.ready.Load() {
		time.Sleep(time.Millisecond)
	}
	if !h.ready.Load() {
		t.Fatal("host did not become ready")
	}

	var renderErr error
	h.onMainSync(func() {
		if err := h.createWindowOnMain(proto.CreateWindow{Width: 160, Height: 120, Title: "ShotTest"}, false); err != nil {
			renderErr = err
			return
		}
		if h.renderer == nil {
			renderErr = err
			return
		}
		_ = h.renderer.Resize(160, 120, 1)
		h.appPlan = scene.FramePlan{
			Viewport: image.Rect(0, 0, 160, 120),
			Scale:    1,
			Layers: []scene.LayerGPU{
				{Transform: scene.IdentityTransform(), Opacity: 1, Flags: scene.LayerGPUFlagVisible},
			},
			Primitives: []scene.Primitive{
				scene.InlineRectPrimitive(0, 0, 0, 160, 120, [4]float32{}, 0, scene.PackRGBA8(245, 245, 245, 255)),
				scene.InlineRectPrimitive(0, 20, 10, 30, 20, [4]float32{}, 0, scene.PackRGBA8(10, 180, 90, 255)),
			},
			Batches: []scene.DrawBatch{
				{Range: scene.SlabRange{Start: 0, Count: 2}, LayerID: 0, Shader: scene.ShaderSDF},
			},
		}
		markFullSyncPlan(&h.appPlan)
		h.hasAppFrame.Store(true)
		h.hostFrameSeq.Store(5)
		_, renderErr = h.renderer.Render(&h.appPlan, h.appRes)
	})
	if renderErr != nil {
		t.Fatalf("initial Render: %v", renderErr)
	}

	cl, err := ctl.Dial(h.CtlAddr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cl.Close()

	caps, err := cl.Capabilities()
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.LiveHost || !caps.Screenshot || !caps.Chain || !caps.Rules {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	// Direct readback / cached offscreen file write
	outPath := filepath.Join(t.TempDir(), "host-shot.png")
	var fileRes ctl.ScreenshotResult
	if err := cl.DoJSON("screenshot out="+outPath, &fileRes); err != nil {
		t.Fatalf("screenshot out: %v", err)
	}
	if fileRes.Path != outPath || fileRes.Width != 160 || fileRes.Height != 120 || fileRes.FrameSeq != 5 {
		t.Fatalf("unexpected file screenshot result: %+v", fileRes)
	}

	// Node crop via upstream tree + inline base64
	var nodeRes ctl.ScreenshotResult
	if err := cl.DoJSON("screenshot node=12 pad=2 inline=true backend=software", &nodeRes); err != nil {
		t.Fatalf("screenshot node: %v", err)
	}
	if nodeRes.NodeID != 12 || nodeRes.Width != 34 || nodeRes.Height != 24 || nodeRes.PNGBase64 == "" {
		t.Fatalf("unexpected node screenshot result: %+v", nodeRes)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(nodeRes.PNGBase64)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil {
		t.Fatalf("png decode: %v", err)
	}
	px := color.NRGBAModel.Convert(img.At(10, 10)).(color.NRGBA)
	want := color.NRGBA{R: 10, G: 180, B: 90, A: 255}
	if px != want {
		t.Fatalf("pixel (10,10) = %+v, want %+v", px, want)
	}
}
