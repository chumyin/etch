package scene

import (
	"time"

	"ekesti.dev/etch/gfx/geom"
)

// CompositorLayerKind identifies the OS compositor promotion role of a layer.
type CompositorLayerKind uint8

const (
	// CompositorVibrancy promotes a native OS backdrop material (NSVisualEffectView / Mica / Acrylic).
	CompositorVibrancy CompositorLayerKind = iota
	// CompositorNativeView promotes an embedded native platform view (NSView / HWND / GtkWidget).
	CompositorNativeView
	// CompositorVideo promotes a zero-copy hardware video surface (IOSurface / DComp visual).
	CompositorVideo
	// CompositorIdleAnim promotes a simple OS-composited idle animation (e.g. breathing caret)
	// so the app can sleep at 0 CPU wakeups and 0 GPU frames.
	CompositorIdleAnim
)

// CompositorLayerFlags holds per-layer promotion hints.
type CompositorLayerFlags uint32

const (
	// CompositorFlagClipped indicates Clip restricts the visible portion of Rect.
	CompositorFlagClipped CompositorLayerFlags = 1 << iota
	// CompositorFlagInteractive allows pointer hit-testing to reach the promoted layer.
	CompositorFlagInteractive
	// CompositorFlagOpaque hints that the promoted layer has no transparent pixels.
	CompositorFlagOpaque
	// CompositorFlagRounded indicates ClipRadius > 0 requires corner clipping.
	CompositorFlagRounded
	// CompositorFlagGlassInteractive requests interactive Liquid Glass feedback
	// on macOS 26+ (NSGlassEffectView effectIsInteractive).
	CompositorFlagGlassInteractive
)

// CompositorVibrancy material IDs carried in CompositorLayer.Material.
const (
	CompositorMaterialNone uint16 = iota
	// CompositorMaterialGlassRegular requests macOS 26+ Liquid Glass (Regular style).
	CompositorMaterialGlassRegular
	// CompositorMaterialGlassClear requests macOS 26+ Liquid Glass (Clear style).
	CompositorMaterialGlassClear
)

// CompositorLayer is a pointer-free descriptor of one promoted OS compositor layer.
type CompositorLayer struct {
	ID         uint32
	Kind       CompositorLayerKind
	_          [3]byte
	Flags      CompositorLayerFlags
	ZOrder     int32
	Opacity    float32
	ClipRadius float32
	Material   uint16
	XFIdx      uint16
	Handle     uintptr
	Rect       geom.RectF
	Clip       geom.RectF
}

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

// OverlayAnim describes one natively lowerable animation driving a DriverOverlayLayer property.
type OverlayAnim struct {
	Prop        OverlayProp
	Curve       OverlayCurve
	From        float32
	To          float32
	Bezier      [4]float32
	Duration    time.Duration
	Elapsed     time.Duration
	Repeat      int
	Autoreverse bool
}

// DriverOverlayLayer describes a static rect/rrect-clipped leaf layer with compositor-native
// animations driven directly by an OS compositor (CoreAnimation / DirectComposition).
type DriverOverlayLayer struct {
	ID           uint64
	Rect         geom.RectF
	CornerRadius float32
	Color        [4]float32
	Opacity      float32
	AnchorX      float32
	AnchorY      float32
	TranslateX   float32
	TranslateY   float32
	ScaleX       float32
	ScaleY       float32
	Rotate       float32
	ZOrder       int32
	XFIdx        uint16
	HasClip      bool
	ClipRect     geom.RectF
	ClipRadius   float32
	Anims        []OverlayAnim
}
