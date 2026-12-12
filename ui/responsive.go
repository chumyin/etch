package ui

import (
	"cmp"
	"math"
	"slices"

	"github.com/ekesti/etch/gfx/geom"
)

func (c *Ctx) Viewport() geom.RectF {
	if c == nil || c.v == nil || c.v.surf == nil {
		return geom.RectF{}
	}
	if c.curScope != 0 && int(c.curScope) < len(c.v.scopes) {
		c.v.scopes[c.curScope].readsViewport = true
		if !slices.Contains(c.v.viewportScopes, c.curScope) {
			c.v.viewportScopes = append(c.v.viewportScopes, c.curScope)
		}
	}
	return c.v.surf.DIPViewport()
}

func (c *Ctx) Scale() float32 {
	if c == nil || c.v == nil || c.v.surf == nil {
		return 1
	}
	if c.curScope != 0 && int(c.curScope) < len(c.v.scopes) {
		c.v.scopes[c.curScope].readsScale = true
		if !slices.Contains(c.v.scaleScopes, c.curScope) {
			c.v.scaleScopes = append(c.v.scaleScopes, c.curScope)
		}
	}
	return cmp.Or(max(c.v.surf.Scale(), 0), 1)
}

func (c *Ctx) TextScale() float32 {
	if c == nil || c.v == nil {
		return 1
	}
	return c.v.textScale()
}

func (c *Ctx) HighContrast() bool {
	return c != nil && c.v != nil && c.v.surf != nil && c.v.surf.Env().Preferences.HighContrast
}

func (v *View) filterDirtyScopes(ids []scopeID, pred func(*scopeSlot) bool) []scopeID {
	kept := ids[:0]
	for _, sc := range ids {
		if int(sc) < len(v.scopes) && v.scopes[sc].alive && pred(&v.scopes[sc]) {
			v.markScopeDirtyFlag(sc)
			kept = append(kept, sc)
		}
	}
	return kept
}

func (v *View) notifyViewportAndScaleScopes() {
	if v == nil || v.surf == nil {
		return
	}
	if vp := v.surf.DIPViewport(); vp != v.lastResizeVP {
		v.lastResizeVP, v.viewportResized = vp, true
		v.viewportScopes = v.filterDirtyScopes(v.viewportScopes, func(s *scopeSlot) bool { return s.readsViewport })
		v.markLayoutDirty()
		if len(v.dirtyScopes) > 0 {
			v.markBuildDirty()
		}
	}
	if sc := v.surf.Scale(); sc != v.lastResizeScale {
		v.lastResizeScale = sc
		v.scaleScopes = v.filterDirtyScopes(v.scaleScopes, func(s *scopeSlot) bool { return s.readsScale })
		v.markLayoutDirty()
		if len(v.dirtyScopes) > 0 {
			v.markBuildDirty()
		}
	}
}

func Responsive(c *Ctx, fn func(c *Ctx, w, h float32)) Handle {
	box := Box(c).Fill()
	if box.id == 0 {
		return box
	}
	st := UseState(c, Size2D{})
	box.OnLayout(func(bounds, _ geom.RectF) {
		w, h, prev := float32(bounds.W), float32(bounds.H), st.Peek()
		if (w <= 0 && h <= 0 && (prev.W > 0 || prev.H > 0)) ||
			(math.Abs(float64(w-prev.W)) < 0.5 && math.Abs(float64(h-prev.H)) < 0.5) {
			return
		}
		st.Set(Size2D{W: w, H: h})
	})
	box.Body(func() {
		Boundary(c, func(c *Ctx) {
			sz := st.Get(c)
			if fn != nil {
				fn(c, sz.W, sz.H)
			}
		})
	})
	return box
}
