package engine

import (
	"bytes"
	"encoding/base64"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

func TestDevScreenshotStandaloneSurface(t *testing.T) {
	rec := probe.NewRecorder(true)
	rt := NewRuntime(RuntimeOptions{
		Backend: "software",
		Probe:   rec,
	})
	defer rt.Close()

	srv, err := ctl.Listen("127.0.0.1:0", rec, ctl.Hooks{})
	if err != nil {
		t.Fatalf("ctl.Listen: %v", err)
	}
	defer srv.Close()

	var built bool
	s := NewOffscreenSurface(OffscreenSurfaceOptions{
		Runtime:          rt,
		Backend:          "software",
		Width:            100,
		Height:           80,
		Scale:            1,
		Now:              func() time.Duration { return 16 * time.Millisecond },
		NoResidencyTimer: true,
		Callbacks: Callbacks{
			OnBuild: func(surf *Surface, _ input.DirtyScope) {
				if built {
					return
				}
				built = true
				sc := surf.Scene()
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 100, 80, [4]float32{}, 0, scene.PackRGBA8(255, 255, 255, 255)),
					scene.InlineRectPrimitive(0, 10, 10, 40, 30, [4]float32{}, 0, scene.PackRGBA8(15, 170, 240, 255)),
				})
			},
		},
	})
	defer s.Detach()

	// Wire screenshot command just like attachDevControl does when ETCH_DEV_CTL is set.
	unsub := ctl.RegisterRawCommand(ctl.CmdScreenshot, func(args []string, rawArgs string) (any, error) {
		return s.handleCtlScreenshot(args, rawArgs)
	})
	defer unsub()

	s.MarkDirty(input.DirtyTree)
	s.StepFrame(input.SurfaceEvent{Timestamp: 16 * time.Millisecond})

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cl.Close()

	caps, err := cl.Capabilities()
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Screenshot {
		t.Fatalf("expected Capabilities.Screenshot=true, got %+v", caps)
	}

	// File output + crop + explicit backend=software (exercises cached offscreen CaptureCache path).
	outPath := filepath.Join(t.TempDir(), "surface-shot.png")
	var res ctl.ScreenshotResult
	if err := cl.DoJSON("screenshot out="+outPath+" crop=10,10,20,15 backend=software", &res); err != nil {
		t.Fatalf("screenshot file: %v", err)
	}
	if res.Path != outPath || res.Width != 20 || res.Height != 15 || res.PNGBase64 != "" {
		t.Fatalf("unexpected file screenshot result: %+v", res)
	}
	if res.FullWidth != 100 || res.FullHeight != 80 || len(res.SHA256) != 64 {
		t.Fatalf("unexpected metadata: %+v", res)
	}

	// Inline base64 + node bounds lookup (uses ReadbackDirect fast path with backend=auto).
	unsubNode := ctl.RegisterNodeBoundsLookup(func(id uint64) (ctl.Rect, bool, error) {
		if id == 7 {
			return ctl.Rect{X: 10, Y: 10, W: 12, H: 12}, true, nil
		}
		return ctl.Rect{}, false, nil
	})
	defer unsubNode()

	var nodeRes ctl.ScreenshotResult
	if err := cl.DoJSON("screenshot node=7 pad=2 inline=true", &nodeRes); err != nil {
		t.Fatalf("screenshot node inline: %v", err)
	}
	if nodeRes.NodeID != 7 || nodeRes.Width != 16 || nodeRes.Height != 16 || nodeRes.PNGBase64 == "" {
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
	px := color.NRGBAModel.Convert(img.At(8, 8)).(color.NRGBA)
	want := color.NRGBA{R: 15, G: 170, B: 240, A: 255}
	if px != want {
		t.Fatalf("pixel (8,8) = %+v, want %+v", px, want)
	}
}
