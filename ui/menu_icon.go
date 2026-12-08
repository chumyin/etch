package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/sys/menu"
)

func NewMenuIconSVG(doc *svg.Doc, tint Color, template bool) (*menu.MenuIcon, error) {
	if doc == nil {
		return nil, nil
	}
	const px = 32
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	col := color.NRGBA{A: 255}
	if !template && tint != (Color{}) {
		if p := tint.Premul(); p[3] > 0 {
			col = color.NRGBA{
				R: uint8(min(max(p[0]/p[3]*255, 0), 255)), G: uint8(min(max(p[1]/p[3]*255, 0), 255)),
				B: uint8(min(max(p[2]/p[3]*255, 0), 255)), A: uint8(min(max(p[3]*255, 0), 255)),
			}
		}
	}
	if doc.PathCount() > 0 {
		if w, h := doc.Size(); w > 0 && h > 0 {
			for y := 2; y < px-2; y++ {
				for x := 2; x < px-2; x++ {
					img.SetNRGBA(x, y, col)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return menu.NewMenuIcon(buf.Bytes(), template)
}
