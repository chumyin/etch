package paint

// BrushKind selects how a vector path fill or stroke is shaded.
type BrushKind uint8

const (
	BrushSolid BrushKind = iota
	BrushLinear
	BrushRadial
)

// SpreadMethod controls how gradients behave outside [0, 1].
type SpreadMethod uint8

const (
	SpreadPad SpreadMethod = iota
	SpreadRepeat
	SpreadReflect
)

// ColorInterp controls color interpolation space along gradient stops.
type ColorInterp uint8

const (
	InterpSRGB ColorInterp = iota
	InterpLinearRGB
	InterpOKLab
)

// GradientStop defines a normalized stop offset in [0, 1] and straight-alpha sRGB color.
type GradientStop struct {
	Offset float32
	Color  Color
}

// Brush describes a solid color or linear/radial gradient fill or stroke brush.
// When Transform is zero-valued, identity is assumed.
type Brush struct {
	Kind        BrushKind
	Spread      SpreadMethod
	Interp      ColorInterp
	Color       Color
	P0          PtF
	P1          PtF
	Center      PtF
	InnerRadius float32
	Radius      float32
	Transform   Mat2D
	Stops       []GradientStop
}

// SolidBrush constructs a solid-color Brush.
func SolidBrush(c Color) Brush {
	return Brush{Kind: BrushSolid, Color: c}
}

// LinearGradientBrush constructs a linear gradient Brush from p0 to p1.
func LinearGradientBrush(p0, p1 PtF, stops []GradientStop) Brush {
	return Brush{
		Kind:   BrushLinear,
		Spread: SpreadPad,
		P0:     p0,
		P1:     p1,
		Stops:  stops,
	}
}

// RadialGradientBrush constructs a radial gradient Brush centered at center.
func RadialGradientBrush(center PtF, innerR, outerR float32, stops []GradientStop) Brush {
	return Brush{
		Kind:        BrushRadial,
		Spread:      SpreadPad,
		Center:      center,
		InnerRadius: innerR,
		Radius:      outerR,
		Stops:       stops,
	}
}
