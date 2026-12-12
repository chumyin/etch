package uitest

import (
	"testing"

	osinput "github.com/ekesti/etch/internal/os/input"
)

func TestToOSSurfaceEventKindExplicitMapping(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   EventKind
		want osinput.SurfaceEventKind
	}{
		{SurfaceFrame, osinput.SurfaceFrame},
		{SurfaceResize, osinput.SurfaceResize},
		{PointerMove, osinput.PointerMove},
		{PointerDown, osinput.PointerDown},
		{PointerUp, osinput.PointerUp},
		{PointerCancel, osinput.PointerCancel},
		{PointerLeave, osinput.PointerLeave},
		{PointerScroll, osinput.PointerScroll},
		{PointerZoom, osinput.PointerZoom},
		{KeyPressed, osinput.KeyPressed},
		{KeyReleased, osinput.KeyReleased},
		{TextInput, osinput.TextInput},
		{SurfaceCommand, osinput.SurfaceCommand},
		{AccessAction, osinput.AccessAction},
		{SurfaceLowMemory, osinput.SurfaceLowMemory},
		{TouchDown, osinput.TouchDown},
		{PointerLookUp, osinput.PointerLookUp},
	}
	for _, tc := range cases {
		if got := toOSSurfaceEventKind(tc.in); got != tc.want {
			t.Fatalf("toOSSurfaceEventKind(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
