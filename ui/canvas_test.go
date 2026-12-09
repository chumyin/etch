package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gpu/software"
)

func TestCanvasPrimitivesDrawOverAndCtxNow(t *testing.T) {
	sr := software.NewRenderer(128, 128, 1)
	defer sr.Destroy()

	svgDoc, err := svg.Parse([]byte(`<svg viewBox="0 0 24 24"><rect x="2" y="2" width="20" height="20" fill="#00ff00"/></svg>`))
	if err != nil {
		t.Fatalf("svg.Parse: %v", err)
	}
	pathCmds, err := svg.ParsePath("M 0 0 L 20 0 L 10 20 Z")
	if err != nil {
		t.Fatalf("svg.ParsePath: %v", err)
	}
	grad := LinearGradient(0, ColorStop(0, RGBA(1, 0, 0, 1)), ColorStop(1, RGBA(0, 0, 1, 1)))

	var gotNow time.Duration
	var imgHandle gpu.ImageHandle
	var texHandle gpu.TextureHandle
	var textLay *text.Layout

	var childRef = NewRef()
	v := NewHeadlessView(sr, 128, 128, 1, func(c *Ctx) {
		gotNow = c.Now()
		res := c.Resources()
		if imgHandle.ID == 0 && res.Images != nil {
			pix := []byte{
				255, 255, 0, 255, 255, 255, 0, 255,
				255, 255, 0, 255, 255, 255, 0, 255,
			}
			imgHandle, _ = res.Images.AllocHandle(2, 2, 8, gpu.FormatRGBA8Premul, pix)
		}
		if !texHandle.Valid() && res.Textures != nil {
			texHandle, _ = res.Textures.Register(gpu.ExternalTextureDesc{
				Kind:          gpu.ExternalHandleSoftwareBuffer,
				Width:         1,
				Height:        1,
				Format:        gpu.TexFormatRGBA8Premul,
				Premultiplied: true,
				CPUPixels:     []byte{0, 255, 255, 255},
				CPUStride:     4,
			})
		}
		if textLay == nil && c.TextSystem() != nil {
			textLay = c.TextSystem().LayoutFrom(nil, text.Params{
				Text:  "Hello Go",
				Style: TextStyle{Size: 12},
			})
		}

		// Parent box with Draw (under child) + child box + DrawOver (on top of child).
		Box(c).Size(Px(128), Px(128)).Bg(RGBA(0, 0, 0, 1)).
			Draw(func(cv *Canvas, rect geom.RectF) {
				cv.Shadow(geom.RectF{X: 4, Y: 4, W: 20, H: 20}, [4]float32{4, 4, 4, 4}, Shadow{Blur: 2, Color: RGBA(1, 1, 1, 0.5)})
				cv.FillRect(geom.RectF{X: 0, Y: 0, W: 16, H: 16}, RGBA(1, 0, 0, 1))
				cv.FillRoundedRect(geom.RectF{X: 16, Y: 0, W: 16, H: 16}, [4]float32{4, 4, 4, 4}, RGBA(0, 1, 0, 1))
				cv.FillBrush(geom.RectF{X: 32, Y: 0, W: 16, H: 16}, [4]float32{}, grad)
				cv.Border(geom.RectF{X: 48, Y: 0, W: 16, H: 16}, [4]float32{2, 2, 2, 2}, 2, RGBA(1, 1, 1, 1))
				cv.Line([2]float32{0, 20}, [2]float32{16, 20}, 2, RGBA(1, 1, 0, 1))
				cv.Line([2]float32{20, 20}, [2]float32{36, 36}, 2, RGBA(0, 1, 1, 1))

				cv.PushTranslate(40, 20)
				cv.FillPath(svg.Path{Cmds: pathCmds}, svg.FillNonZero, RGBA(1, 0, 1, 1))
				cv.FillPathBrush(svg.Path{Cmds: pathCmds}, svg.FillNonZero, grad)
				cv.StrokePath(svg.Path{Cmds: pathCmds}, svg.StrokeStyle{Width: 1.5, Cap: svg.CapRound, Join: svg.JoinRound}, RGBA(1, 1, 1, 1))
				cv.PopTransform()

				cv.PushScale(1, 1)
				cv.PushOpacity(0.5)
				cv.DrawSVG(svgDoc, geom.RectF{X: 70, Y: 0, W: 20, H: 20})
				cv.PopOpacity()
				cv.PopTransform()

				if imgHandle.ID != 0 {
					cv.DrawImage(geom.RectF{X: 70, Y: 24, W: 12, H: 12}, imgHandle, geom.RectF{}, Color{}, 2)
				}
				if texHandle.Valid() {
					cv.DrawTexture(geom.RectF{X: 86, Y: 24, W: 12, H: 12}, texHandle, geom.RectF{}, Color{}, 0, true)
				}
				if textLay != nil {
					cv.DrawText(4, 50, textLay, RGBA(1, 1, 1, 1))
					cv.DrawTextColored(4, 70, textLay, RGBA(1, 1, 1, 1), []TextColorSpan{
						{Start: 0, End: 5, Color: RGBA(1, 0, 0, 1)},
						{Start: 6, End: 8, Color: RGBA(0, 1, 0, 1)},
					})
				}
			}).
			DrawOver(func(cv *Canvas, rect geom.RectF) {
				// Paint pure blue overlay over right half of child box [0,96,40,32].
				cv.PushClip(geom.RectF{X: 20, Y: 96, W: 20, H: 32})
				cv.FillRect(geom.RectF{X: 0, Y: 96, W: 40, H: 32}, RGBA(0, 0, 1, 1))
				cv.PopClip()
			}).
			Body(func() {
				// Child paints solid green across [0,96,40,32].
				Box(c).Ref(childRef).Pos(0, 96).Size(Px(40), Px(32)).Bg(RGBA(0, 1, 0, 1))
			})
	}, ViewOptions{})
	defer v.Detach()

	wantNow := 125 * time.Millisecond
	if _, err := v.StepFrame(16*time.Millisecond, wantNow); err != nil {
		t.Fatalf("StepFrame: %v", err)
	}
	if gotNow != wantNow {
		t.Fatalf("Ctx.Now() = %v, want %v", gotNow, wantNow)
	}

	var pixBuf []byte
	w, h, rgba := gpu.ReadbackPixels(sr, 128, 128, &pixBuf)
	if w != 128 || h != 128 || len(rgba) != 128*128*4 {
		t.Fatalf("unexpected readback: %dx%d len=%d", w, h, len(rgba))
	}
	pxAt := func(x, y int) [4]uint8 {
		off := (y*128 + x) * 4
		return [4]uint8{rgba[off], rgba[off+1], rgba[off+2], rgba[off+3]}
	}
	// Left side of child box (x=10, y=110) must be green (not covered by clipped DrawOver).
	if p := pxAt(10, 110); p[1] < 240 || p[2] > 15 {
		t.Fatalf("left child pixel = %v, expected green", p)
	}
	// Right side of child box (x=30, y=110) must be blue (DrawOver painted after child inside PushClip).
	if p := pxAt(30, 110); p[2] < 240 || p[1] > 15 {
		t.Fatalf("right DrawOver pixel = %v, expected blue", p)
	}
}

func TestRetainedDrawLeafZeroLayoutAndZeroAllocs(t *testing.T) {
	sr := software.NewRenderer(64, 64, 1)
	defer sr.Destroy()

	drawRef := NewRef()
	var (
		buildCount atomic.Int32
		drawCount  atomic.Int32
		useBlue    atomic.Bool
	)

	v := NewHeadlessView(sr, 64, 64, 1, func(c *Ctx) {
		buildCount.Add(1)
		Box(c).Size(Px(64), Px(64)).Body(func() {
			Box(c).Ref(drawRef).Size(Px(64), Px(64)).Draw(func(cv *Canvas, rect geom.RectF) {
				drawCount.Add(1)
				col := RGBA(1, 0, 0, 1)
				if useBlue.Load() {
					col = RGBA(0, 0, 1, 1)
				}
				cv.FillRect(rect, col)
			})
		})
	}, ViewOptions{})
	defer v.Detach()

	if _, err := v.StepFrame(16*time.Millisecond, 16*time.Millisecond); err != nil {
		t.Fatalf("initial StepFrame: %v", err)
	}
	if buildCount.Load() != 1 || drawCount.Load() != 1 {
		t.Fatalf("unexpected initial counts build=%d draw=%d", buildCount.Load(), drawCount.Load())
	}

	var pixBuf []byte
	_, _, rgba := gpu.ReadbackPixels(sr, 64, 64, &pixBuf)
	if rgba[0] < 240 || rgba[2] > 15 {
		t.Fatalf("initial pixel = %v, want red", rgba[:4])
	}

	layoutBefore := v.layoutGen
	useBlue.Store(true)
	drawRef.RequestDraw()
	v.RebuildFrame()
	if _, err := v.StepFrame(16*time.Millisecond, 32*time.Millisecond); err != nil {
		t.Fatalf("redraw StepFrame: %v", err)
	}

	if v.layoutGen != layoutBefore {
		t.Fatalf("RequestDraw ran layout pass! layoutGen %d -> %d", layoutBefore, v.layoutGen)
	}
	if buildCount.Load() != 1 {
		t.Fatalf("RequestDraw triggered unexpected rebuild: buildCount=%d", buildCount.Load())
	}
	if drawCount.Load() != 2 {
		t.Fatalf("drawCount = %d, want 2", drawCount.Load())
	}
	_, _, rgba = gpu.ReadbackPixels(sr, 64, 64, &pixBuf)
	if rgba[2] < 240 || rgba[0] > 15 {
		t.Fatalf("redrawn pixel = %v, want blue", rgba[:4])
	}

	var stepTime = 48 * time.Millisecond
	allocs := testing.AllocsPerRun(50, func() {
		useBlue.Store(!useBlue.Load())
		drawRef.RequestDraw()
		stepTime += 16 * time.Millisecond
		_, _ = v.StepFrame(16*time.Millisecond, stepTime)
	})
	if allocs > 0 {
		t.Fatalf("retained RequestDraw + StepFrame allocated %v times/op, want 0", allocs)
	}
}

func BenchmarkRetainedDrawLeafRequestDraw(b *testing.B) {
	sr := software.NewRenderer(64, 64, 1)
	defer sr.Destroy()
	drawRef := NewRef()
	var toggle atomic.Bool
	v := NewHeadlessView(sr, 64, 64, 1, func(c *Ctx) {
		Box(c).Size(Px(64), Px(64)).Body(func() {
			Box(c).Ref(drawRef).Size(Px(64), Px(64)).Draw(func(cv *Canvas, rect geom.RectF) {
				col := RGBA(1, 0, 0, 1)
				if toggle.Load() {
					col = RGBA(0, 0, 1, 1)
				}
				cv.FillRect(rect, col)
			})
		})
	}, ViewOptions{})
	defer v.Detach()
	_, _ = v.StepFrame(16*time.Millisecond, 16*time.Millisecond)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		toggle.Store(i&1 != 0)
		drawRef.RequestDraw()
		_, _ = v.StepFrame(16*time.Millisecond, time.Duration(i+2)*16*time.Millisecond)
	}
}
