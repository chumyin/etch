package ui

import (
	"bytes"
	"image"
	"image/png"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/rt/canvas"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
)

var menuIconRaster struct {
	mu   sync.Mutex
	surf *engine.Surface
	cv   *canvas.Canvas
	sink canvas.CanvasSink
	p    paint.Painter
}

// NewMenuIconSVG rasterizes doc at retina icon resolution (32x32 pixels for
// MenuIconSize points) into a PNG-backed *menu.MenuIcon.
// When template is true, doc's currentColor is drawn in black so macOS can tint
// the icon to match the menu's text color; otherwise tint is applied.
func NewMenuIconSVG(doc *svg.Doc, tint paint.Color, template bool) (*menu.MenuIcon, error) {
	if doc == nil {
		return nil, nil
	}
	drawColor := tint
	if template {
		drawColor = paint.RGBA(0, 0, 0, 1)
	}

	menuIconRaster.mu.Lock()
	if menuIconRaster.surf == nil {
		const size = 16
		menuIconRaster.surf = engine.NewOffscreenSurface(engine.OffscreenSurfaceOptions{
			Backend:          "software",
			Width:            size,
			Height:           size,
			Scale:            2,
			NoResidencyTimer: true,
		})
		menuIconRaster.cv = canvas.NewCanvas(menuIconRaster.surf, 0, 0)
	}
	surf := menuIconRaster.surf
	cv := menuIconRaster.cv

	menuIconRaster.sink.Reset(cv, false)
	menuIconRaster.p.Reset(&menuIconRaster.sink)
	doc.Draw(&menuIconRaster.p, geom.RectF{W: 16, H: 16}, svg.DrawOptions{CurrentColor: drawColor})
	cv.CommitBase()
	surf.StepFrame(input.SurfaceEvent{Kind: input.SurfaceFrame})
	w, h, premul := surf.Capture()
	pixCopy := append([]byte(nil), premul...)
	menuIconRaster.mu.Unlock()

	if w <= 0 || h <= 0 || len(pixCopy) < w*h*4 {
		return nil, nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h*4; i += 4 {
		a := pixCopy[i+3]
		if a == 0 {
			continue
		}
		img.Pix[i+3] = a
		if a == 255 {
			img.Pix[i] = pixCopy[i]
			img.Pix[i+1] = pixCopy[i+1]
			img.Pix[i+2] = pixCopy[i+2]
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
