package platform

import "github.com/ekesti/etch/gfx/geom"

// RunesInUTF16 returns how many runes of s the first units UTF-16 units hold.
func RunesInUTF16(s string, units int) int { return geom.RunesInUTF16(s, units) }
