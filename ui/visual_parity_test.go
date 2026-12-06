package ui

import (
	"testing"
	"time"
)

func TestBackdropBlurEdgeClampingNoStaleOrBlackBleed(t *testing.T) {
	t.Parallel()
	for _, bk := range []string{"software", "metal"} {
		bk := bk
		t.Run(bk, func(t *testing.T) {
			if bk == "software" {
				t.Parallel()
			}
			phase := NewState(0)
			tv, err := NewTestView(func(c *Ctx) {
				ph := phase.Get(c)
				if ph == 0 {
					// Frame 0: flood entire viewport + persistent blur mips with bright magenta.
					Box(c.KeyStr("bright-bg")).Fill().Bg(Hex(0xff00ff)).Body(func() {
						Box(c.KeyStr("blur-warmup")).Pos(0, 0).Size(Px(160), Px(140)).
							Bg(RGBA(1, 0, 1, 0.2)).
							BackdropFilters(FilterBlur(16))
					})
					return
				}
				// Frame 1: slate background + bright green bar at x=64..80 under glass touching (0, 0).
				Box(c.KeyStr("dark-bg")).Fill().Bg(Hex(0x182838)).Body(func() {
					Box(c.KeyStr("green-bar")).Pos(64, 0).Size(Px(16), Px(100)).Bg(Hex(0x00ff00))
					Box(c.KeyStr("glass-edge")).Pos(0, 0).Size(Px(80), Px(80)).
						Bg(RGBA(0.05, 0.08, 0.12, 0.25)).
						BackdropFilters(FilterBlur(16))
				})
			}, TestViewOptions{Width: 160, Height: 140, Scale: 1, Backend: bk})
			if err != nil {
				if bk == "software" {
					t.Fatalf("NewTestView(software): %v", err)
				}
				t.Skipf("backend %s unavailable on host: %v", bk, err)
			}
			defer tv.Close()

			tv.StepFrame(0)
			phase.Set(1)
			tv.StepFrame(16 * time.Millisecond)

			if err := tv.AuditParity(2); err != nil {
				t.Fatalf("%s AuditParity: %v", bk, err)
			}

			w, _, pix := tv.Readback()
			for _, pt := range [][2]int{{2, 2}, {12, 2}, {2, 20}} {
				off := (pt[1]*w + pt[0]) * 4
				r, g, b := pix[off], pix[off+1], pix[off+2]
				// Must not leak magenta from frame 0 or drop to pure black edge halo.
				if r > 35 || b > 75 || g < 15 {
					t.Fatalf("%s edge pixel (%d,%d) showed stale/black bleed: rgb=(%d,%d,%d)", bk, pt[0], pt[1], r, g, b)
				}
			}
		})
	}
}
