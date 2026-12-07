//go:build darwin && !ios

package darwin

import (
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
)

func TestSyncOverlaysCoreAnimationHelpers(t *testing.T) {
	load()
	loadSurface()

	r, g, b, a := unpremulRGBA([4]float32{0.5, 0.25, 0.125, 0.5})
	if r < 0.99 || g < 0.49 || b < 0.24 || a != 0.5 {
		t.Fatalf("unpremulRGBA = (%v, %v, %v, %v)", r, g, b, a)
	}

	ca := buildCABasicAnimation("opacity", driver.OverlayAnim{
		Prop:     driver.OverlayPropOpacity,
		Curve:    driver.OverlayCurveCosine,
		From:     1,
		To:       0,
		Duration: 1200 * time.Millisecond,
		Elapsed:  150 * time.Millisecond,
		Repeat:   -1,
	}, caCurrentMediaTime())
	if ca == 0 {
		t.Fatal("buildCABasicAnimation returned nil")
	}
	if got := msgFloat(ca, sel("duration")); got < 0.59 || got > 0.61 {
		t.Fatalf("cosine CA duration = %v, want 0.6s", got)
	}
	if !sendBool(ca, "autoreverses") {
		t.Fatal("expected cosine CA animation autoreverses=YES")
	}

	// Nil/unattached surface handles clear and empty overlay lists safely.
	var emptySurf surface
	if !emptySurf.SyncOverlays(nil) {
		t.Fatal("SyncOverlays(nil) should return true")
	}
	if emptySurf.SyncOverlays([]driver.OverlayLayer{{ID: 1, Rect: geom.RectF{W: 2, H: 18}}}) {
		t.Fatal("SyncOverlays on detached surface should return false")
	}
}
