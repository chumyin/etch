package hit

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"math"
)


func (r *Router) setCursor(res *RouterResult, c input.Cursor) {
	res.Cursor = c
	if r.cursor != c {
		r.cursor = c
		res.CursorChanged = true
	}
}
