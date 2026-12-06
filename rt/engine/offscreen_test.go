package engine

import (
	"testing"

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/sys/input"
)

func TestOffscreenSurfaceParityAndTextures(t *testing.T) {
	t.Parallel()
	var reqCount int
	var gotCursor input.Cursor
	var gotIME input.TextInputState
	var gotDelta *input.AccessDelta
	var gotTree *input.AccessTree

	rt := NewRuntime(RuntimeOptions{Backend: "software"})
	defer rt.Close()

	var built bool
	acc := NewAccessSync()
	surf := NewOffscreenSurface(OffscreenSurfaceOptions{
		Runtime:          rt,
		Backend:          "software",
		Width:            64,
		Height:           48,
		Scale:            1,
		NoResidencyTimer: true,
		OnRequestFrame:   func() { reqCount++ },
		OnCursor:         func(c input.Cursor) { gotCursor = c },
		OnTextInput:      func(st input.TextInputState) { gotIME = st },
		OnAccessDelta:    func(d *input.AccessDelta) { gotDelta = d },
		OnAccessTree:     func(tr *input.AccessTree) { gotTree = tr },
		Callbacks: Callbacks{
			OnBuild: func(s *Surface, _ input.DirtyScope) {
				if built {
					return
				}
				built = true
				sc := s.Scene()
				expL, _ := sc.Layers().Alloc(scene.LayerDesc{
					Parent:    0,
					Flags:     scene.LayerVisible | scene.LayerExportTexture | scene.LayerExportOnly,
					Opacity:   1,
					Transform: scene.IdentityTransform(),
					ExportID:  5,
				})
				sc.AllocChunk(0, 0, []scene.Primitive{
					scene.InlineRectPrimitive(0, 0, 0, 64, 48, [4]float32{}, 0, scene.PackRGBA8(15, 30, 45, 255)),
				})
				sc.AllocChunk(expL, 1, []scene.Primitive{
					scene.InlineRectPrimitive(expL, 400, 300, 16, 16, [4]float32{}, 0, scene.PackRGBA8(11, 22, 33, 255)),
				})
			},
			OnAccess: func(s *Surface) {
				acc.Reset()
				acc.Upsert(input.AccessNode{
					ID:    1,
					Role:  input.RoleButton,
					Label: "Offscreen Button",
				})
				acc.SetFocus(1)
				acc.Flush(s)
			},
		},
	})
	defer surf.Detach()

	// Dirty marks coalesce into a single OnRequestFrame until StepFrame runs.
	surf.MarkDirty(input.DirtyTree)
	surf.MarkDirty(input.DirtyPaint)
	if reqCount != 1 {
		t.Fatalf("expected coalesced OnRequestFrame count 1, got %d", reqCount)
	}
	if !surf.NeedsFrame() {
		t.Fatal("expected NeedsFrame() true before StepFrame")
	}

	// Cursor and TextInput parity on headless offscreen Surface.
	surf.SetCursor(input.CursorPointer)
	if surf.Cursor() != input.CursorPointer || gotCursor != input.CursorPointer {
		t.Fatalf("cursor mismatch: surf=%v cb=%v", surf.Cursor(), gotCursor)
	}
	ime := input.TextInputState{Active: true, Text: "abc", Start: 1, End: 2}
	surf.SetTextInput(ime)
	if !surf.TextInputState().Active || surf.TextInputState().Text != "abc" || gotIME.Text != "abc" {
		t.Fatalf("IME state mismatch: surf=%+v cb=%+v", surf.TextInputState(), gotIME)
	}

	// Enable accessibility and step a frame: triggers OnAccess, AdvanceFrame, and renders passes.
	surf.SetAccessibility(true)
	surf.StepFrame(input.SurfaceEvent{Kind: input.SurfaceFrame})
	if surf.NeedsFrame() {
		t.Fatal("expected NeedsFrame() false after StepFrame")
	}
	if gotDelta == nil || gotTree == nil || surf.AccessTree() == nil || surf.AccessTree().Focus != 1 || len(surf.AccessTree().Nodes) != 1 {
		t.Fatalf("accessibility sync failed: delta=%v tree=%+v surfTree=%+v", gotDelta, gotTree, surf.AccessTree())
	}

	// Offscreen ExportTexture & PassExport readback.
	desc, ok := surf.ExportTexture()
	if !ok || desc.Width != 64 || desc.Height != 48 {
		t.Fatalf("ExportTexture failed: ok=%v desc=%+v", ok, desc)
	}
	passPix := make([]byte, 16*16*4)
	_, pw, ph, pok := surf.ReadbackExportPass(5, passPix)
	if !pok || pw != 16 || ph != 16 || passPix[0] != 11 || passPix[1] != 22 || passPix[2] != 33 {
		t.Fatalf("ReadbackExportPass(5) mismatch: ok=%v %dx%d px0=%v", pok, pw, ph, passPix[:4])
	}
	if pd, ok := surf.ExportPassTexture(5); !ok || pd.Width != 16 || pd.Height != 16 {
		t.Fatalf("ExportPassTexture(5) invalid: ok=%v desc=%+v", ok, pd)
	}

	// Runtime.Textures watcher marks surface dirty on external texture Update,
	// and AdvanceFrame retires old generation OnRelease after 3 frames.
	released := 0
	h, ok := rt.Textures.Register(gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         4,
		Height:        4,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     make([]byte, 4*4*4),
		CPUStride:     16,
		OnRelease:     func() { released++ },
	})
	if !ok || !h.Valid() {
		t.Fatal("Runtime.Textures.Register failed")
	}
	unwatch := rt.Textures.Watch(h.ID, func() {
		surf.MarkDirty(input.DirtyPaint)
	})
	defer unwatch()

	_, _ = rt.Textures.Update(h, gpu.ExternalTextureDesc{
		Kind:          gpu.ExternalHandleSoftwareBuffer,
		Width:         4,
		Height:        4,
		Format:        gpu.TexFormatRGBA8Premul,
		Premultiplied: true,
		CPUPixels:     make([]byte, 4*4*4),
		CPUStride:     16,
	})
	if !surf.NeedsFrame() || reqCount < 2 {
		t.Fatalf("expected Watch callback to wake surface: needs=%v reqCount=%d", surf.NeedsFrame(), reqCount)
	}
	for range 3 {
		surf.StepFrame(input.SurfaceEvent{Kind: input.SurfaceFrame})
	}
	if released != 1 {
		t.Fatalf("expected 3-frame retire ring to release gen 1 after 3 frames, got released=%d", released)
	}
}
