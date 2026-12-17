package ui

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/svg"
	"github.com/ekesti/etch/sys/input"
)

type SVGOpts struct {
	Width, Height      float32
	CurrentColor, Tint Color
	Dark               bool
	Fit                svg.FitMode
	Alt, TestID        string
}

type svgNodeState struct {
	doc  *svg.Doc
	opts SVGOpts
}

func SVG(c *Ctx, doc *svg.Doc, opts ...SVGOpts) Handle {
	var o SVGOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	var natW, natH float32
	if doc != nil {
		natW, natH = doc.Size()
	}
	w, h := o.Width, o.Height
	if w > 0 && h <= 0 {
		h = w
		if natW > 0 && natH > 0 {
			h = w * natH / natW
		}
	} else if h > 0 && w <= 0 {
		w = h
		if natW > 0 && natH > 0 {
			w = h * natW / natH
		}
	} else if w <= 0 && h <= 0 {
		w, h = natW, natH
	}
	handle := Box(c).Size(Px(max(w, 0)), Px(max(h, 0)))
	if o.Alt != "" || o.TestID != "" {
		handle = handle.Access(Access{Role: input.RoleImage, Label: o.Alt, TestID: o.TestID})
	}
	if handle.id != 0 && c != nil && c.v != nil && doc != nil {
		v := c.v
		setNodeSparse(v, handle.id, sparseSVG, &v.svgs, &svgNodeState{doc: doc, opts: o})
		v.markNodeDirty(handle.id, nodeDirtySubtreeEmit)
	}
	return handle
}

func (v *View) emitSVGNode(rect geom.RectF, sv *svgNodeState) (uint32, uint32) {
	if sv == nil || sv.doc == nil {
		return 0, 0
	}
	start := v.enc.ItemCount()
	v.prepareCanvas().DrawSVG(sv.doc, rect, svg.DrawOptions{
		CurrentColor:  sv.opts.CurrentColor.Premul(),
		OverrideColor: sv.opts.Tint.Premul(),
		HasOverride:   sv.opts.Tint.a > 0 || sv.opts.Tint.exprHandle() != 0,
		Dark:          sv.opts.Dark,
		Fit:           sv.opts.Fit,
	})
	end := v.enc.ItemCount()
	if end <= start {
		return 0, 0
	}
	return uint32(start), uint32(end)
}
