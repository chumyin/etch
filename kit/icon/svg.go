// Package icon provides GPU-native vector Icon and Image UI components backed
// by gfx/svg path compilation, plus a curated catalog of crisp 24x24 icons.
package icon

import (
	"github.com/ekesti/etch/gfx/paint"
	"github.com/ekesti/etch/gfx/svg"
)

// ParsePath parses an SVG 1.1 path data string (d attribute) into Etch PathCmds.
func ParsePath(d string) ([]paint.PathCmd, error) {
	return svg.ParsePath(d)
}

// MustParsePath parses d with ParsePath and panics if d is invalid.
func MustParsePath(d string) []paint.PathCmd {
	return svg.MustParsePath(d)
}
