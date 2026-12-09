package host

import (
	"image"
	"runtime"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

type stubDevClient struct {
	cmds []string
}

func (s *stubDevClient) Command(line string) (ctl.Response, error) {
	s.cmds = append(s.cmds, line)
	return ctl.Response{OK: true}, nil
}

func (s *stubDevClient) DoJSON(_ string, _ any) error     { return nil }
func (s *stubDevClient) Capabilities() (ctl.Capabilities, error) {
	return ctl.Capabilities{LiveHost: true}, nil
}
func (s *stubDevClient) Close() error                     { return nil }

func TestOverlayPillErrorDiffScrubInspectorAndPassThrough(t *testing.T) {
	t.Parallel()
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()

	st := devtools.NewStore(&stubDevClient{})
	st.Nodes = []ui.DevNodeInfo{
		{ID: 1, Kind: "Col", Bounds: geom.RectF{X: 20, Y: 20, W: 240, H: 140}, FlexDir: "col", Gap: 8},
		{ID: 2, Kind: "Box", Parent: 1, Bounds: geom.RectF{X: 28, Y: 28, W: 200, H: 40}, Pad: [4]float32{6, 6, 6, 6}, TestID: "card-1"},
		{ID: 3, Kind: "Box", Parent: 1, Bounds: geom.RectF{X: 28, Y: 76, W: 200, H: 40}, TestID: "card-2"},
	}
	st.NodeByID = map[uint64]ui.DevNodeInfo{1: st.Nodes[0], 2: st.Nodes[1], 3: st.Nodes[2]}
	st.NodeChildren = map[uint64][]uint64{1: {2, 3}}
	st.AuditLayout = ctl.AuditLayoutResult{
		Issues: []ctl.LayoutIssue{{Kind: "clip_overflow", Detail: "overflow", NodeID: 3}},
	}
	st.HoveredNodeID.Set(2)
	st.SelectedNodeID.Set(2)
	st.ShowAuditOverlay.Set(true)
	st.TogglePinFlex(1)

	ov.SetStore(st)
	ov.SetAlwaysShowPill(true)
	ov.SetDiffEnabled(true)
	ov.SetDevToolsOpen(true)
	ov.SetPickerActive(true)
	ov.SetDiffBoxes([]DiffBox{
		{Rect: image.Rect(30, 30, 120, 70), Kind: "added"},
		{Rect: image.Rect(40, 90, 160, 130), Kind: "modified"},
	})

	if !ov.Render(720, 480, 1, false, now) {
		t.Fatal("expected Overlay.Render to succeed")
	}
	if ov.view == nil {
		t.Fatal("expected Overlay headless view initialized")
	}
	if rep := ov.view.Dev().AuditLayout(); len(rep.Issues) > 0 {
		t.Fatalf("unexpected Overlay AuditLayout issues: %+v", rep.Issues)
	}

	// Pass-through test: clicking empty canvas top-left should NOT be consumed by Overlay.
	if ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 8, Y: 8, Button: 1}) {
		t.Fatal("expected top-left canvas click to pass through Overlay")
	}

	// Trigger Scrub banner and Esc dismiss.
	exited := false
	ov.SetCallbacks(OverlayCallbacks{OnExitScrub: func() { exited = true }})
	ov.SetScrubActive(true)
	ov.Render(720, 480, 1, false, now.Add(16*time.Millisecond))
	if !ov.RouteEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}) || !exited {
		t.Fatal("expected Esc to exit scrub mode via Overlay.RouteEvent")
	}

	// Error card modal should intercept canvas clicks and dismiss on Esc.
	dismissed := false
	ov.SetCallbacks(OverlayCallbacks{OnDismiss: func() { dismissed = true }})
	ov.SetError("Build Failed", "syntax error in ui/app.go:42")
	ov.Render(720, 480, 1, false, now.Add(32*time.Millisecond))
	if !ov.RouteEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10, Button: 1}) {
		t.Fatal("expected Error Card scrim to intercept pointer events")
	}
	if !ov.RouteEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}) || !dismissed {
		t.Fatal("expected Esc to dismiss Error Card")
	}

	// Check software premul alpha overlay compositing produces visible pixels.
	ov.SetBuilding("ui/app.go")
	ov.Render(360, 240, 1, false, now.Add(64*time.Millisecond))
	pix, _, w, ht, ok := ov.ReadbackPixels(nil)
	if !ok || w != 360 || ht != 240 {
		t.Fatalf("ReadbackPixels failed: ok=%v %dx%d", ok, w, ht)
	}
	dst := make([]byte, len(pix))
	blendPremulRGBAOver(dst, pix, len(dst))
	nonZero := 0
	for i := 3; i < len(dst); i += 4 {
		if dst[i] != 0 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("expected non-zero composited alpha pixels from Pill 2.0")
	}
}

func TestOverlayMetalOffscreenExportTexture(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Metal offscreen export only runs on darwin")
	}
	now := time.Unix(1700000000, 0)
	ov := NewOverlay(func() time.Time { return now })
	defer ov.Destroy()
	ov.SetAlwaysShowPill(true)
	if !ov.Render(400, 300, 2, true, now) {
		t.Fatal("expected Metal Overlay.Render to succeed")
	}
	desc, ok := ov.ExportTexture()
	if !ok || desc.Handle == 0 || desc.Width != 800 || desc.Height != 600 {
		t.Fatalf("expected valid Metal ExportOffscreenTexture, got ok=%v desc=%+v", ok, desc)
	}
}

func TestHostPickerHoverSelectAndEscCancel(t *testing.T) {
	t.Parallel()
	var hovered, selected []uint64
	activeStates := []bool{}
	picker := NewHostPicker(
		func(wx, wy float32) (uint64, string, bool) {
			if wx >= 50 && wy >= 50 {
				return 42, "Card#hero", true
			}
			return 0, "", false
		},
		func(id uint64) { hovered = append(hovered, id) },
		func(id uint64) { selected = append(selected, id) },
		func(active bool) { activeStates = append(activeStates, active) },
	)

	picker.SetActive(true)
	if !picker.HandleEvent(driver.SurfaceEvent{Kind: input.PointerMove, X: 80, Y: 90}) {
		t.Fatal("expected PointerMove consumed by active HostPicker")
	}
	if len(hovered) == 0 || hovered[len(hovered)-1] != 42 {
		t.Fatalf("expected hover node 42, got %v", hovered)
	}
	if !picker.HandleEvent(driver.SurfaceEvent{Kind: input.PointerDown, X: 80, Y: 90, Button: 1}) {
		t.Fatal("expected PointerDown consumed by active HostPicker")
	}
	if len(selected) != 1 || selected[0] != 42 || picker.Active() {
		t.Fatalf("expected node 42 selected and picker deactivated; selected=%v active=%v", selected, picker.Active())
	}

	picker.SetActive(true)
	if !picker.HandleEvent(driver.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape}) || picker.Active() {
		t.Fatal("expected Esc to deactivate HostPicker")
	}
}
