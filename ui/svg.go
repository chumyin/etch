package ui

import (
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
		if v.svgs == nil {
			v.svgs = make(map[NodeID]*svgNodeState, 8)
		}
		v.svgs[handle.id] = &svgNodeState{doc: doc, opts: o}
		v.markNodeDirty(handle.id, nodeDirtySubtreeEmit)
	}
	return handle
}
