package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/sys/input"
)

// SVGOpts configures sizing, color resolution, fit mode, and accessibility for ui.SVG.
type SVGOpts struct {
	W            float32
	H            float32
	CurrentColor Color
	Tint         Color
	HasTint      bool
	Dark         bool
	Fit          svg.FitMode
	Label        string
	TestID       string
}

// SVG renders a compiled *svg.Doc directly onto the GPU/software vector pipeline
// through *paint.Painter -> rt/canvas.CanvasSink -> scene.PrimCurve.
func SVG(c *Ctx, doc *svg.Doc, opts ...SVGOpts) Handle {
	var o SVGOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	natW, natH := float32(0), float32(0)
	if doc != nil {
		natW, natH = doc.Size()
	}
	w, h := o.W, o.H
	switch {
	case w > 0 && h > 0:
	case w > 0 && natW > 0 && natH > 0:
		h = w * natH / natW
	case h > 0 && natW > 0 && natH > 0:
		w = h * natW / natH
	case w <= 0 && h <= 0:
		w, h = natW, natH
	case w > 0:
		h = w
	case h > 0:
		w = h
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}

	handle := Box(c).Size(Px(w), Px(h))
	if o.Label != "" || o.TestID != "" {
		handle = handle.Access(Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}
	if doc == nil || w <= 0 || h <= 0 {
		return handle
	}

	var shaper svg.TextShaper
	if doc.HasText() && c != nil && c.v != nil && c.v.rt != nil && c.v.rt.Text != nil {
		shaper = svg.NewTextSystemShaper(c.v.rt.Text)
	}
	curCol := o.CurrentColor.Paint()
	tintCol := o.Tint.Paint()
	hasTint := o.HasTint
	dark := o.Dark
	fit := o.Fit

	return handle.Draw(func(p *paint.Painter, bounds geom.RectF) {
		doc.Draw(p, bounds, svg.DrawOptions{
			CurrentColor:  curCol,
			OverrideColor: tintCol,
			HasOverride:   hasTint,
			Dark:          dark,
			Fit:           fit,
			TextShaper:    shaper,
		})
	})
}
