package icon

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// Path describes one vector subpath sequence and its fill/stroke styling.
type Path struct {
	Cmds        []paint.PathCmd
	Fill        bool
	Stroke      bool
	FillRule    paint.FillRule
	StrokeWidth float32
}

// Def defines a reusable multi-path vector icon in viewBox coordinates.
type Def struct {
	Name          string
	ViewBoxW      float32
	ViewBoxH      float32
	DefaultStroke float32
	Paths         []Path
}

// StrokeDef constructs a stroked icon Def over a square viewBox from SVG path strings.
func StrokeDef(name string, viewBox, strokeW float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:   MustParsePath(s),
			Stroke: true,
		}
	}
	return Def{
		Name:          name,
		ViewBoxW:      viewBox,
		ViewBoxH:      viewBox,
		DefaultStroke: strokeW,
		Paths:         paths,
	}
}

// FillDef constructs a non-zero filled icon Def over a square viewBox from SVG path strings.
func FillDef(name string, viewBox float32, d ...string) Def {
	paths := make([]Path, len(d))
	for i, s := range d {
		paths[i] = Path{
			Cmds:     MustParsePath(s),
			Fill:     true,
			FillRule: paint.FillNonZero,
		}
	}
	return Def{
		Name:     name,
		ViewBoxW: viewBox,
		ViewBoxH: viewBox,
		Paths:    paths,
	}
}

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
	col := color.Paint()

	h := ui.Box(c).Size(ui.Px(sz), ui.Px(sz))
	if o.Label != "" || o.TestID != "" {
		h = h.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return h.Draw(func(p *paint.Painter, bounds geom.RectF) {
		bw := float32(bounds.W)
		bh := float32(bounds.H)
		if bw <= 0 || bh <= 0 || len(def.Paths) == 0 {
			return
		}
		s := min(bw/vbW, bh/vbH)
		if s <= 0 {
			return
		}
		ox := (bw - vbW*s) * 0.5
		oy := (bh - vbH*s) * 0.5
		p.PushTranslate(ox, oy)
		p.PushScale(s, s)
		for i := range def.Paths {
			pt := &def.Paths[i]
			if len(pt.Cmds) == 0 {
				continue
			}
			if pt.Fill {
				p.FillPath(pt.Cmds, pt.FillRule, col)
			}
			if pt.Stroke || !pt.Fill {
				sw := pt.StrokeWidth
				if sw <= 0 {
					sw = strokeW
				}
				p.StrokePath(pt.Cmds, sw, col)
			}
		}
		p.PopTransform()
		p.PopTransform()
	})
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

// Image renders a retained GPU image into a box node using Painter.Image.
func Image(c *ui.Ctx, img gpu.ImageHandle, opts ...ImageOpts) ui.Handle {
	var o ImageOpts
	if len(opts) > 0 {
		o = opts[0]
	}

	sz := o.Size
	if sz <= 0 {
		sz = 16
	}
	w, h := o.W, o.H
	if w <= 0 {
		w = sz
	}
	if h <= 0 {
		h = sz
	}

	uv := o.UV
	if uv.W <= 0 || uv.H <= 0 {
		uv = geom.RectF{X: 0, Y: 0, W: 1, H: 1}
	}

	tintColor := o.Tint
	if tintColor.A <= 0 {
		tintColor = ui.RGBA(1, 1, 1, 1)
	}
	tint := tintColor.Paint()

	var radii [4]float32
	if o.Radius > 0 {
		radii = paint.Radii(o.Radius)
	}

	handle := ui.Box(c).Size(ui.Px(w), ui.Px(h))
	if o.Label != "" || o.TestID != "" {
		handle = handle.Access(ui.Access{
			Role:   input.RoleImage,
			Label:  o.Label,
			TestID: o.TestID,
		})
	}

	return handle.Draw(func(p *paint.Painter, bounds geom.RectF) {
		if img.ID == 0 || bounds.W <= 0 || bounds.H <= 0 {
			return
		}
		p.Image(bounds, radii, img, uv, tint)
	})
}
