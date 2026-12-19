package software

import (
	"bytes"
	"testing"

	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestGlyphSamplingInvariantToAtlasSlot(t *testing.T) {
	t.Parallel()
	const (
		pageW, pageH = 512, 512
		gw, gh       = 15, 13
		screenW      = 800
		screenH      = 600
	)
	mask := make([]byte, gw*gh)
	for y := range gh {
		for x := range gw {
			mask[y*gw+x] = byte((x*37 + y*53 + 17) & 0xFF)
		}
	}

	renderAtSlot := func(slotX, slotY int) []byte {
		t.Helper()
		pa := atlas.NewPaged(atlas.Options{BPP: 1, InitialSize: pageW, MaxPageSize: pageW, MaxPages: 1})
		slot, ok := pa.Alloc(gw, gh, 1)
		if !ok {
			t.Fatal("atlas alloc failed")
		}
		pg := pa.Page(slot.Page)
		pix := pg.Pixels()
		for y := range gh {
			copy(pix[(slotY+y)*pg.W+slotX:], mask[y*gw:(y+1)*gw])
		}
		sc := makeTestScene(screenW, screenH, 1)
		sc.ClearColor = [4]float32{248.0 / 255, 250.0 / 255, 252.0 / 255, 1}
		sc.GlyphMetrics = []scene.GlyphMetric{{
			U0:        float32(slotX) / pageW,
			V0:        float32(slotY) / pageH,
			DU:        float32(gw) / pageW,
			DV:        float32(gh) / pageH,
			W:         gw,
			H:         gh,
			Page:      uint32(slot.Page),
			AtlasKind: uint32(scene.AtlasMask),
		}}
		scene.EmitGlyphRunChunks(sc, []scene.GlyphPosInput{
			{X: 254.258, Y: 577.436, MetricIdx: 0},
		}, 0, 0, [4]float32{15.0 / 255, 23.0 / 255, 42.0 / 255, 1}, 0, 0, scene.ClipNone, 0, scene.BucketUnified)
		r := NewRenderer(screenW, screenH, 1)
		if _, err := r.Render(sc, nil, gpu.Resources{MaskAtlas: pa}); err != nil {
			t.Fatalf("Render(slot %d,%d): %v", slotX, slotY, err)
		}
		return bytes.Clone(r.Pixels())
	}

	ref := renderAtSlot(0, 36)
	for _, pos := range [][2]int{{79, 52}, {173, 68}, {286, 36}, {379, 52}} {
		got := renderAtSlot(pos[0], pos[1])
		if !bytes.Equal(ref, got) {
			t.Fatalf("atlas slot (%d,%d) rendered different pixels than (0,36)", pos[0], pos[1])
		}
	}
}
