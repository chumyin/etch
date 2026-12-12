package ui

import (
	"bytes"
	"image/png"

	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/internal/rt"
	"github.com/ekesti/etch/sys/menu"
)

// NewMenuIconSVG rasterizes doc at 32x32 pixels (16pt @ 2x) into a PNG-backed
// *menu.MenuIcon using Etch's SVG emitter and L1 software rasterizer.
// When template is true, all paints render in opaque black so macOS AppKit can
// tint the alpha mask to match menu text ink; otherwise tint resolves currentColor.
func NewMenuIconSVG(doc *svg.Doc, tint Color, template bool) (*menu.MenuIcon, error) {
	if doc == nil {
		return nil, nil
	}
	const scale, px = 2, 32
	opts := svg.DrawOptions{CurrentColor: tint.Premul(), Fit: svg.FitContain, AlignX: 0.5, AlignY: 0.5, HasAlign: true}
	if template {
		black := [4]float32{0, 0, 0, 1}
		opts.CurrentColor, opts.OverrideColor, opts.HasOverride = black, black, true
	}
	img := rt.RasterizeSVG(doc, px, scale, opts)
	if img == nil {
		return nil, nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return menu.NewMenuIcon(buf.Bytes(), template)
}
