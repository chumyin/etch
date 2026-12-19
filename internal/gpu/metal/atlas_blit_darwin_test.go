//go:build darwin

package metal

import (
	"testing"

	"ekesti.dev/etch/internal/gfx/atlas"
	"ekesti.dev/etch/internal/gfx/gpu"
	"ekesti.dev/etch/internal/gfx/scene"
)

// TestMetalBlitFenceSynchronizesBindlessAtlasReads verifies that staged GPU
// blit uploads into bindless TexTable atlas pages are synchronized via an
// MTLFence before fragment shaders sample them in the same command buffer.
// Without an explicit blit->fragment fence, Apple Silicon's concurrent Blit and
// Fragment engines race on indirect argument-buffer texture reads, causing
// newly uploaded glyphs to drop out or clip mid-glyph on their first frame.
func TestMetalBlitFenceSynchronizesBindlessAtlasReads(t *testing.T) {
	const (
		W, H   = 512, 512
		cols   = 16
		rows   = 16
		glyphW = 24
		glyphH = 24
	)

	for _, useShared := range []bool{true, false} {
		name := "private_staged"
		if useShared {
			name = "uma_shared"
		}
		t.Run(name, func(t *testing.T) {
			r, err := NewOffscreenRenderer(W, H, 1)
			if err != nil {
				t.Fatalf("NewOffscreenRenderer: %v", err)
			}
			defer r.Destroy()
			r.store.useSharedTextures = useShared

			pa := atlas.NewPaged(atlas.Options{
				BPP:         1,
				InitialSize: 512,
				MaxPageSize: 2048,
				MaxPages:    8,
			})
			res := gpu.Resources{MaskAtlas: pa}

			solid := make([]byte, glyphW*glyphH)
			for i := range solid {
				solid[i] = 0xFF
			}

			// Frame 0: seed Page 0 so slot.uploaded becomes true (forcing UMA
			// subsequent sub-rect uploads onto the GPU blit encoder path).
			seedSlot, ok := pa.Alloc(glyphW, glyphH, 1)
			if !ok {
				t.Fatal("seed Alloc failed")
			}
			pa.Put(seedSlot, solid, glyphW)
			sc0 := testScene(W, H, 1)
			sc0.ClearColor = [4]float32{0, 0, 0, 1}
			plan0 := compileTestPlan(r, sc0, scene.CullCPU, false)
			if _, err := r.Render(sc0, plan0, res); err != nil {
				t.Fatalf("Frame 0 Render: %v", err)
			}
			if err := r.Present(); err != nil {
				t.Fatalf("Frame 0 Present: %v", err)
			}

			pix := make([]byte, W*H*4)
			// Repeat across several bursts so multi-rect blits spanning >64KB
			// staging buffers and multiple pages are exercised on their first frame.
			for iter := 0; iter < 4; iter++ {
				sc := testScene(W, H, 1)
				sc.ClearColor = [4]float32{0, 0, 0, 1}

				var slots [cols * rows]atlas.Slot
				for i := range slots {
					sl, ok := pa.Alloc(glyphW, glyphH, uint64(iter+2))
					if !ok {
						t.Fatalf("iter %d glyph %d Alloc failed", iter, i)
					}
					pa.Put(sl, solid, glyphW)
					slots[i] = sl
				}

				for i, sl := range slots {
					pg := pa.Page(sl.Page)
					gx := float32((i%cols)*(W/cols) + 4)
					gy := float32((i/cols)*(H/rows) + 4)
					u0 := float32(sl.X) / float32(pg.W)
					v0 := float32(sl.Y) / float32(pg.H)
					du := float32(sl.W) / float32(pg.W)
					dv := float32(sl.H) / float32(pg.H)
					sc.Items = append(sc.Items, scene.Item{
						Geom:    [4]float32{gx, gy, glyphW, glyphH},
						Color0:  [4]float32{1, 1, 1, 1},
						Param:   [4]float32{u0, v0, du, dv},
						Kind:    scene.PackItemKind(scene.KindGlyph, 0, uint8(scene.AtlasMask)),
						ClipIdx: -1,
						Extra0:  float32(sl.Page),
						XFFlags: scene.PackXFFlags(0, 0),
					})
				}
				addTestBounds(sc)
				plan := compileTestPlan(r, sc, scene.CullGPU, false)

				if _, err := r.Render(sc, plan, res); err != nil {
					t.Fatalf("iter %d Render: %v", iter, err)
				}
				if err := r.Present(); err != nil {
					t.Fatalf("iter %d Present: %v", iter, err)
				}
				_, rw, rh, ok := r.Readback(pix)
				if !ok || rw != W || rh != H {
					t.Fatalf("iter %d Readback failed: ok=%v %dx%d", iter, ok, rw, rh)
				}

				// Verify both top and bottom interiors of every single glyph quad
				// were sampled with full white coverage (catching mid-glyph blit races).
				bad := 0
				for i := range slots {
					cx := (i%cols)*(W/cols) + 4 + glyphW/2
					cyTop := (i/cols)*(H/rows) + 4 + 3
					cyBot := (i/cols)*(H/rows) + 4 + glyphH - 4
					for _, cy := range [2]int{cyTop, cyBot} {
						off := (cy*W + cx) * 4
						if pix[off] < 240 || pix[off+1] < 240 || pix[off+2] < 240 {
							bad++
						}
					}
				}
				if bad > 0 {
					t.Fatalf("iter %d (%s): %d/%d glyph sample points missing/dim on first frame after blit upload",
						iter, name, bad, len(slots)*2)
				}
			}
		})
	}
}
