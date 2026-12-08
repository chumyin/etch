package engine

import (
	"fmt"
	"image"
)

// failing when any channel delta exceeds maxDelta.
func ComparePixels(label string, got, want []byte, width, height, maxDelta int) error {
	wantLen := width * height * 4
	if len(got) != wantLen || len(want) != wantLen {
		return fmt.Errorf("%s: buffer size mismatch got=%d want=%d expected=%d", label, len(got), len(want), wantLen)
	}
	var worstDelta, worstIdx, over int
	for i := range want {
		d := int(got[i]) - int(want[i])
		if d < 0 {
			d = -d
		}
		if d > maxDelta {
			over++
		}
		if d > worstDelta {
			worstDelta = d
			worstIdx = i
		}
	}
	if worstDelta > maxDelta {
		px := worstIdx / 4
		x, y := px%width, px/width
		return fmt.Errorf("%s: maxDelta=%d exceeds %d at (%d,%d) over=%d got=%v want=%v",
			label, worstDelta, maxDelta, x, y, over,
			got[px*4:px*4+4], want[px*4:px*4+4])
	}
	return nil
}
