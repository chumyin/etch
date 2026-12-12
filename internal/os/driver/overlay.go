package driver

import "github.com/ekesti/etch/internal/gfx/scene"

type (
	OverlayProp  = scene.OverlayProp
	OverlayCurve = scene.OverlayCurve
	OverlayAnim  = scene.OverlayAnim
	OverlayLayer = scene.DriverOverlayLayer
)

const (
	OverlayPropOpacity    = scene.OverlayPropOpacity
	OverlayPropTranslateX = scene.OverlayPropTranslateX
	OverlayPropTranslateY = scene.OverlayPropTranslateY
	OverlayPropScaleX     = scene.OverlayPropScaleX
	OverlayPropScaleY     = scene.OverlayPropScaleY
	OverlayPropScale      = scene.OverlayPropScale
	OverlayPropRotate     = scene.OverlayPropRotate

	OverlayCurveLinear = scene.OverlayCurveLinear
	OverlayCurveBezier = scene.OverlayCurveBezier
	OverlayCurveCosine = scene.OverlayCurveCosine
)

// OverlayHost is an optional surface extension that lowers eligible idle-scene
// leaf animations directly to OS compositor layers and animations.
type OverlayHost interface {
	SyncOverlays(layers []OverlayLayer) bool
}
