package scene


// BlendMode selects the Porter-Duff / W3C compositing blend mode for an isolated layer pass.
type BlendMode uint8

const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
	BlendPlus
	BlendSrcIn
	BlendDstIn
	BlendSrcOut
	BlendPlusLighter
)

// MaskMode selects how a referenced MaskLayer is sampled when compositing a masked layer pass.
type MaskMode uint8

const (
	MaskNone MaskMode = iota
	MaskAlpha
	MaskLuminance
	MaskInvertedAlpha
)

