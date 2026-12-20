package driver

import "testing"

func TestFitWindow(t *testing.T) {
	work := Rect{X: 0, Y: 38, Width: 1800, Height: 1087}
	for _, tt := range []struct {
		name string
		r    Rect
		want Rect
	}{
		{"inside", Rect{100, 100, 800, 600}, Rect{100, 100, 800, 600}},
		{"taller", Rect{100, 266, 800, 1410}, Rect{100, 38, 800, 1087}},
		{"wider", Rect{-500, 100, 2000, 600}, Rect{0, 100, 1800, 600}},
		{"above the top", Rect{100, -400, 800, 600}, Rect{100, 38, 800, 600}},
		{"below the bottom", Rect{100, 1120, 800, 600}, Rect{100, 1075, 800, 600}},
		{"off the left", Rect{-790, 100, 800, 600}, Rect{-700, 100, 800, 600}},
		{"off the right", Rect{1750, 100, 800, 600}, Rect{1700, 100, 800, 600}},
		{"smaller than the minimum", Rect{-100, 100, 60, 40}, Rect{0, 100, 60, 40}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := FitWindow(tt.r, work, 100, 50); got != tt.want {
				t.Errorf("FitWindow(%+v) = %+v, want %+v", tt.r, got, tt.want)
			}
		})
	}
}

func TestClampWindowSize(t *testing.T) {
	for _, tt := range []struct {
		name         string
		w, h         int
		minS, maxS   Size
		wantW, wantH int
	}{
		{"unconstrained", 800, 600, Size{}, Size{}, 800, 600},
		{"below min", 340, 400, Size{640, 480}, Size{}, 640, 480},
		{"above max", 2000, 1400, Size{}, Size{1200, 900}, 1200, 900},
		{"mixed axes", 340, 1200, Size{640, 480}, Size{1280, 900}, 640, 900},
		{"min overrides max", 400, 400, Size{640, 480}, Size{500, 300}, 640, 480},
		{"negative limits ignored", 800, 600, Size{-100, -100}, Size{-50, -50}, 800, 600},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gotW, gotH := ClampWindowSize(tt.w, tt.h, tt.minS, tt.maxS)
			if gotW != tt.wantW || gotH != tt.wantH {
				t.Errorf("ClampWindowSize(%d, %d, %+v, %+v) = (%d, %d), want (%d, %d)",
					tt.w, tt.h, tt.minS, tt.maxS, gotW, gotH, tt.wantW, tt.wantH)
			}
		})
	}
}
