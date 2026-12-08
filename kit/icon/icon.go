package icon

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)


// IconOpts configures rendering and accessibility metadata for Icon.
type IconOpts struct {
	Size        float32
	Color       ui.Color
	StrokeWidth float32
	Label       string
	TestID      string
}

// Icon renders a GPU-native vector icon scaled uniformly to fit its bounds.
// Size defaults to 16, Color defaults to opaque white when alpha <= 0, and
// StrokeWidth defaults to def.DefaultStroke (or 1.75).
func Icon(c *ui.Ctx, def Def, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	vbW := def.ViewBoxW
	if vbW <= 0 {
		vbW = 24
	}
	vbH := def.ViewBoxH
	if vbH <= 0 {
		vbH = 24
	}
	strokeW := o.StrokeWidth
	if strokeW <= 0 {
		strokeW = def.DefaultStroke
	}
	if strokeW <= 0 {
		strokeW = 1.75
	}
	color := o.Color
	if color.A <= 0 {
		color = ui.RGBA(1, 1, 1, 1)
	}

	h := ui.Box(c).Size(ui.Px(sz), ui.Px(sz))
	if o.Label != "" || o.TestID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

}

// ImageOpts configures sizing, rounded corners, UV crop, tint, and accessibility
// metadata for Image.
type ImageOpts struct {
	Size   float32
	W      float32
	H      float32
	Tint   ui.Color
	Radius float32
	UV     geom.RectF
	Label  string
	TestID string
}


// SVG renders a compiled *svg.Doc inside UI layout using native GPU curves.
func SVG(c *ui.Ctx, doc *svg.Doc, opts ...ui.SVGOpts) ui.Handle {
	return ui.SVG(c, doc, opts...)
}

// IconFromSVG renders a compiled *svg.Doc as a monochrome square icon tinted with Color.
func IconFromSVG(c *ui.Ctx, doc *svg.Doc, opts ...IconOpts) ui.Handle {
	var o IconOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	col := o.Color
	if col.A <= 0 {
		col = ui.RGBA(1, 1, 1, 1)
	}
	return ui.SVG(c, doc, ui.SVGOpts{
		Width:        sz,
		Height:       sz,
		CurrentColor: col,
		Tint:         col,
		Fit:          svg.FitContain,
		Alt:          o.Label,
		TestID:       o.TestID,
	})
}
