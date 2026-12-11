package ui

import (
	"bytes"
	"image"
	"image/png"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/sys/menu"
)

var menuIconRaster struct {
	mu   sync.Mutex
	rend *software.Renderer
	view *View
	doc  *svg.Doc
	opts svg.DrawOptions
	seq  uint64
}

// NewMenuIconSVG rasterizes doc at 32x32 pixels (16pt @ 2x) into a PNG-backed
// *menu.MenuIcon using Etch's SVG emitter and software renderer.
// When template is true, all paints render in opaque black so macOS AppKit can
// tint the alpha mask to match menu text ink; otherwise tint resolves currentColor.
func NewMenuIconSVG(doc *svg.Doc, tint Color, template bool) (*menu.MenuIcon, error) {
	if doc == nil {
		return nil, nil
	}
	const dipSize, scale, px = 16, 2, 32
	opts := svg.DrawOptions{CurrentColor: tint.Premul(), Fit: svg.FitContain, AlignX: 0.5, AlignY: 0.5, HasAlign: true}
	if template {
		black := [4]float32{0, 0, 0, 1}
		opts.CurrentColor, opts.OverrideColor, opts.HasOverride = black, black, true
	}

	menuIconRaster.mu.Lock()
	if menuIconRaster.view == nil {
		menuIconRaster.rend = software.NewRenderer(px, px, scale)
		menuIconRaster.view = NewHeadlessView(menuIconRaster.rend, dipSize, dipSize, scale, func(c *Ctx) {
			Key(c, menuIconRaster.seq, func() {
				Box(c).Size(Px(dipSize), Px(dipSize)).Draw(func(cv *Canvas, b geom.RectF) {
					cv.DrawSVG(menuIconRaster.doc, b, menuIconRaster.opts)
				})
			})
		}, ViewOptions{DisableTasks: true, DisableDevControl: true})
	}
	menuIconRaster.seq++
	menuIconRaster.doc, menuIconRaster.opts = doc, opts
	v := menuIconRaster.view
	if v.svgCurveTbl != nil {
		v.svgCurveTbl.Clear()
	}
	v.lastSentCurveVer, v.hasEmittedOnce, v.pendingFullDamage = 0, false, true
	v.markScopeDirtyFlag(1)
	v.needsBuild.Store(true)
	menuIconRaster.rend.ResetSession()
	_, _ = v.StepFrame(0, 0)
	pixCopy := append([]byte(nil), menuIconRaster.rend.Pixels()...)
	menuIconRaster.doc = nil
	menuIconRaster.mu.Unlock()

	if len(pixCopy) < px*px*4 {
		return nil, nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	for i := 0; i < px*px*4; i += 4 {
		a := pixCopy[i+3]
		if a == 0 {
			continue
		}
		img.Pix[i+3] = a
		if a == 255 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = pixCopy[i], pixCopy[i+1], pixCopy[i+2]
			continue
		}
		half := int(a) / 2
		img.Pix[i] = uint8(min(255, (int(pixCopy[i])*255+half)/int(a)))
		img.Pix[i+1] = uint8(min(255, (int(pixCopy[i+1])*255+half)/int(a)))
		img.Pix[i+2] = uint8(min(255, (int(pixCopy[i+2])*255+half)/int(a)))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return menu.NewMenuIcon(buf.Bytes(), template)
}
