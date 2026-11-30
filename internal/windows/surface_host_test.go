//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"
	"time"

	"github.com/ekesti/etch/internal/platform"
)

func TestSurfaceCaps(t *testing.T) {
	origBuild := windowsBuild
	t.Cleanup(func() { windowsBuild = origBuild })

	for _, tc := range []struct {
		name       string
		build      uint32
		noRedirect bool
		vibrancy   string
		want       platform.HostCaps
	}{
		{
			name:  "redirected",
			build: 26100,
			want:  platform.CapRefreshWait | platform.CapImmediateFrames,
		},
		{
			name:       "direct_composition_no_material",
			build:      26100,
			noRedirect: true,
			want:       platform.CapRefreshWait | platform.CapImmediateFrames | platform.CapDirectComposition,
		},
		{
			name:       "direct_composition_vibrancy_win10",
			build:      19045,
			noRedirect: true,
			vibrancy:   "mica",
			want:       platform.CapRefreshWait | platform.CapImmediateFrames | platform.CapDirectComposition,
		},
		{
			name:       "direct_composition_vibrancy_win11",
			build:      22621,
			noRedirect: true,
			vibrancy:   "mica",
			want:       platform.CapRefreshWait | platform.CapImmediateFrames | platform.CapDirectComposition | platform.CapVibrancy,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			windowsBuild = func() uint32 { return tc.build }
			s := &surface{w: &window{noRedirect: tc.noRedirect, vibrancy: tc.vibrancy}}
			if got := s.Caps(); got != tc.want {
				t.Fatalf("Caps() = %#x, want %#x", got, tc.want)
			}
		})
	}
}

func TestSurfaceSetOpaque(t *testing.T) {
	origBuild := windowsBuild
	t.Cleanup(func() { windowsBuild = origBuild })
	windowsBuild = func() uint32 { return 26100 }

	plain := &surface{w: &window{}}
	plain.SetOpaque(true)
	if !plain.opaqueSet || !plain.opaque {
		t.Fatalf("plain SetOpaque(true): opaque=%v opaqueSet=%v, want true/true", plain.opaque, plain.opaqueSet)
	}
	plain.SetOpaque(false)
	if !plain.opaqueSet || plain.opaque {
		t.Fatalf("plain SetOpaque(false): opaque=%v opaqueSet=%v, want false/true", plain.opaque, plain.opaqueSet)
	}

	material := &surface{w: &window{noRedirect: true, vibrancy: "mica"}}
	material.SetOpaque(true)
	if !material.opaqueSet || material.opaque {
		t.Fatalf("material SetOpaque(true): opaque=%v opaqueSet=%v, want false/true", material.opaque, material.opaqueSet)
	}
	material.w.vibrancy = ""
	material.syncOpacity()
	if !material.opaque {
		t.Fatal("clearing vibrancy should restore opaque=true via syncOpacity")
	}
	material.w.vibrancy = "mica"
	material.syncOpacity()
	if material.opaque {
		t.Fatal("enabling vibrancy should force opaque=false via syncOpacity")
	}
}

func TestSurfaceSetResidency(t *testing.T) {
	s := &surface{w: &window{}}

	for _, tier := range []platform.ResidencyTier{
		platform.ResidencyActive,
		platform.ResidencyTier1A,
	} {
		comp := &compositor{px: make([]uint32, 16)}
		s.comp = comp
		s.SetResidency(tier)
		if s.residency != tier {
			t.Fatalf("residency = %v, want %v", s.residency, tier)
		}
		if s.comp != comp {
			t.Fatalf("tier %v unexpectedly freed software DirectComposition scratch", tier)
		}
	}

	for _, tier := range []platform.ResidencyTier{
		platform.ResidencyTier1B,
		platform.ResidencyHidden,
		platform.ResidencyLowMemory,
	} {
		s.comp = &compositor{px: make([]uint32, 16)}
		s.SetResidency(tier)
		if s.residency != tier {
			t.Fatalf("residency = %v, want %v", s.residency, tier)
		}
		if s.comp != nil {
			t.Fatalf("tier %v did not release software DirectComposition scratch", tier)
		}
		// Calling again with s.comp == nil must remain safe.
		s.SetResidency(tier)
	}
}

func TestSurfaceFrameEvent(t *testing.T) {
	s := &surface{w: &window{}}

	ev0 := s.frameEvent(false)
	if ev0.Kind != platform.SurfaceFrame {
		t.Fatalf("Kind = %v, want %v", ev0.Kind, platform.SurfaceFrame)
	}
	if ev0.Paced {
		t.Fatalf("Paced = true, want false")
	}
	if ev0.Timestamp <= 0 {
		t.Fatalf("Timestamp = %v, want > 0", ev0.Timestamp)
	}
	if ev0.RefreshPeriod != 0 {
		t.Fatalf("RefreshPeriod = %v with unknown rate, want 0", ev0.RefreshPeriod)
	}

	s.cachedRefresh = 120
	s.cachedRefreshValid = true
	ev1 := s.frameEvent(true)
	if !ev1.Paced {
		t.Fatalf("Paced = false, want true")
	}
	if ev1.Timestamp < ev0.Timestamp {
		t.Fatalf("Timestamp regressed: %v < %v", ev1.Timestamp, ev0.Timestamp)
	}
	want120 := time.Second / 120
	if ev1.RefreshPeriod != want120 {
		t.Fatalf("RefreshPeriod = %v, want %v", ev1.RefreshPeriod, want120)
	}

	// invalidateScreenSpace bumps screenSpaceGen past cachedRefreshGen.
	s.cachedRefreshGen = screenSpaceGen
	invalidateScreenSpace()
	if s.cachedRefreshGen == screenSpaceGen {
		t.Fatal("invalidateScreenSpace did not advance screenSpaceGen")
	}

	// Display and DPI transitions must invalidate cached refresh rate.
	s.message(0, wmDisplayChange, 0, 0)
	if s.cachedRefresh != 0 || s.cachedRefreshValid {
		t.Fatalf("wmDisplayChange did not clear cachedRefresh (%v, valid=%v)", s.cachedRefresh, s.cachedRefreshValid)
	}
	s.cachedRefresh = 60
	s.cachedRefreshValid = true
	s.message(0, wmDpiChanged, 0, 0)
	if s.cachedRefresh != 0 || s.cachedRefreshValid {
		t.Fatalf("wmDpiChanged did not clear cachedRefresh (%v, valid=%v)", s.cachedRefresh, s.cachedRefreshValid)
	}
}
