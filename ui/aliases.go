package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/motion"
)

// Zero-cost type and preset aliases so everyday apps need only import ui.
type (
	TextStyle      = text.Style
	TextAlign      = text.Align
	SpringSpec     = motion.SpringSpec
	TransitionSpec = motion.TransitionSpec
	BlendMode      = scene.BlendMode
	MaskMode       = scene.MaskMode
)

// BorderStyle selects how a box border stroke is rasterized.
type BorderStyle uint8

const (
	BorderSolid BorderStyle = iota
	BorderDashed
	BorderDotted
)

// MixSpace selects perceptual Oklab or straight sRGB color interpolation.
type MixSpace uint8

const (
	MixOklab MixSpace = iota
	MixSRGB
)

const (
	BlendNormal      = scene.BlendNormal
	BlendMultiply    = scene.BlendMultiply
	BlendScreen      = scene.BlendScreen
	BlendOverlay     = scene.BlendOverlay
	BlendDarken      = scene.BlendDarken
	BlendLighten     = scene.BlendLighten
	BlendColorDodge  = scene.BlendColorDodge
	BlendColorBurn   = scene.BlendColorBurn
	BlendHardLight   = scene.BlendHardLight
	BlendSoftLight   = scene.BlendSoftLight
	BlendDifference  = scene.BlendDifference
	BlendExclusion   = scene.BlendExclusion
	BlendHue         = scene.BlendHue
	BlendSaturation  = scene.BlendSaturation
	BlendColor       = scene.BlendColor
	BlendLuminosity  = scene.BlendLuminosity
	BlendPlus        = scene.BlendPlus
	BlendSrcIn       = scene.BlendSrcIn
	BlendDstIn       = scene.BlendDstIn
	BlendSrcOut      = scene.BlendSrcOut
	BlendPlusLighter = scene.BlendPlusLighter

	MaskNone          = scene.MaskNone
	MaskAlpha         = scene.MaskAlpha
	MaskLuminance     = scene.MaskLuminance
	MaskInvertedAlpha = scene.MaskInvertedAlpha
)

var (
	SpringSnappy   = motion.SpringSnappy
	SpringGentle   = motion.SpringGentle
	SpringBouncy   = motion.SpringBouncy
	SpringCritical = motion.SpringCritical

	EaseStandard = motion.EaseStandard
	EaseInOut    = motion.EaseInOut
	EaseOutCubic = motion.EaseOutCubic

	TransitionDefault = motion.DefaultTransitionSpec
	TransitionInstant = motion.TransitionSpec{Instant: true}

	TextAlignStart  = text.Start
	TextAlignCenter = text.Center
	TextAlignEnd    = text.End
	TextAlignLeft   = text.Left
	TextAlignRight  = text.Right
)
