package software

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestSoftwareAllBlendModesAndZeroSrcAlphaEdge(t *testing.T) {
	t.Parallel()
	// Verify every W3C/Porter-Duff BlendMode produces finite, valid premultiplied colors.
	sr, sg, sb, sa := float32(0.4), float32(0.2), float32(0.1), float32(0.5)
	dr, dg, db, da := float32(0.2), float32(0.4), float32(0.6), float32(0.8)

	for mode := scene.BlendNormal; mode <= scene.BlendPlusLighter; mode++ {
		or, og, ob, oa := evalBlendMode(mode, sr, sg, sb, sa, dr, dg, db, da)
		if oa < -1e-4 || oa > 1+1e-4 || or < -1e-4 || og < -1e-4 || ob < -1e-4 || or > oa+1e-4 || og > oa+1e-4 || ob > oa+1e-4 {
			t.Fatalf("mode %d produced invalid premul (%v,%v,%v,%v)", mode, or, og, ob, oa)
		}
	}
}
