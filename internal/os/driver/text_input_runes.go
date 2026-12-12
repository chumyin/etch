package driver

import (
	"github.com/ekesti/etch/internal/os/input"
)

// RunesInUTF16 returns how many runes of s the first units UTF-16 units hold.
func RunesInUTF16(s string, units int) int { return input.RunesInUTF16(s, units) }
