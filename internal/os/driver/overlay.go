package driver

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
)

// OverlayProp identifies an animated layer property supported by OS compositor lowering.
type OverlayProp uint8

const (
	OverlayPropOpacity OverlayProp = iota
	OverlayPropTranslateX
	OverlayPropTranslateY
	OverlayPropScaleX
	OverlayPropScaleY
	OverlayPropScale
	OverlayPropRotate
)

// OverlayCurve identifies an analytic animation timing curve supported natively by OS compositors.
type OverlayCurve uint8

const (
	OverlayCurveLinear OverlayCurve = iota
	OverlayCurveBezier
	OverlayCurveCosine
)

// OverlayAnim describes one natively lowerable animation driving an OverlayLayer property.
type OverlayAnim struct {
	Prop        OverlayProp
	Curve       OverlayCurve
	From        float32
	To          float32
	Bezier      [4]float32
	Duration    time.Duration
	Elapsed     time.Duration
	Repeat      int  // 0 = once, -1 = infinite, N > 0 = repeat N additional cycles
	Autoreverse bool
}

// OverlayLayer describes a static rect/rrect-clipped leaf layer with compositor-native
// animations that an OS compositor (CoreAnimation / DirectComposition) can drive while
// the app's GPU render loop pauses.
type OverlayLayer struct {
	ID           uint64
	Rect         geom.RectF // surface DIPs
	CornerRadius float32    // DIPs
	Color        [4]float32 // premultiplied sRGB RGBA
	Opacity      float32    // base resolved opacity (excluding animated Opacity track)
	AnchorX      float32    // normalized pivot in [0..1] (0.5 center)
	AnchorY      float32
	TranslateX   float32 // current static transform offsets at promotion time
	TranslateY   float32
	ScaleX       float32 // 1 = identity
	ScaleY       float32 // 1 = identity
	Rotate       float32 // radians
	ZOrder       int32
	HasClip      bool
	ClipRect     geom.RectF // surface DIPs
	ClipRadius   float32    // uniform corner radius in DIPs
	Anims        []OverlayAnim
}

// OverlayHost is an optional surface extension that lowers eligible idle-scene
// leaf animations directly to OS compositor layers and animations.
type OverlayHost interface {
	// SyncOverlays installs or updates lowered compositor overlay layers, or clears
	// them when layers is empty. Returning false falls back to L1 GPU pacing.
	SyncOverlays(layers []OverlayLayer) bool
}
