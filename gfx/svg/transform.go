package svg

import (
	"fmt"
	"math"
	"strings"

	"github.com/ekesti/etch/gfx/geom"
)

// Align specifies viewBox alignment within its destination viewport.
type Align uint8

const (
	AlignXMidYMid Align = iota
	AlignNone
	AlignXMinYMin
	AlignXMidYMin
	AlignXMaxYMin
	AlignXMinYMid
	AlignXMaxYMid
	AlignXMinYMax
	AlignXMidYMax
	AlignXMaxYMax
)

// MeetOrSlice controls aspect-preserving fitting inside a viewport.
type MeetOrSlice uint8

const (
	AspectMeet MeetOrSlice = iota
	AspectSlice
)

// ParsePreserveAspectRatio parses an SVG preserveAspectRatio attribute value.
func ParsePreserveAspectRatio(s string) (Align, MeetOrSlice, bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return AlignXMidYMid, AspectMeet, false
	}
	idx := 0
	if fields[idx] == "defer" {
		idx++
		if idx >= len(fields) {
			return AlignXMidYMid, AspectMeet, false
		}
	}
	var align Align
	switch fields[idx] {
	case "none":
		return AlignNone, AspectMeet, true
	case "xMinYMin":
		align = AlignXMinYMin
	case "xMidYMin":
		align = AlignXMidYMin
	case "xMaxYMin":
		align = AlignXMaxYMin
	case "xMinYMid":
		align = AlignXMinYMid
	case "xMidYMid":
		align = AlignXMidYMid
	case "xMaxYMid":
		align = AlignXMaxYMid
	case "xMinYMax":
		align = AlignXMinYMax
	case "xMidYMax":
		align = AlignXMidYMax
	case "xMaxYMax":
		align = AlignXMaxYMax
	default:
		return AlignXMidYMid, AspectMeet, false
	}
	mos := AspectMeet
	if idx+1 < len(fields) && fields[idx+1] == "slice" {
		mos = AspectSlice
	}
	return align, mos, true
}


func alignFactors(a Align) (float32, float32) {
	switch a {
	case AlignXMinYMin:
		return 0, 0
	case AlignXMidYMin:
		return 0.5, 0
	case AlignXMaxYMin:
		return 1, 0
	case AlignXMinYMid:
		return 0, 0.5
	case AlignXMaxYMid:
		return 1, 0.5
	case AlignXMinYMax:
		return 0, 1
	case AlignXMidYMax:
		return 0.5, 1
	case AlignXMaxYMax:
		return 1, 1
	default:
		return 0.5, 0.5
	}
}

