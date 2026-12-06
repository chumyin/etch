package ui

import (
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/rt/binding"
	"github.com/ekesti/etch/rt/motion"
)

// Zero-cost type and preset aliases so everyday apps need only import ui.
type (
	TextStyle      = text.Style
	TextAlign      = text.Align
	SpringSpec     = motion.SpringSpec
	TweenSpec      = motion.TweenSpec
	TransitionSpec = motion.TransitionSpec
	BlendMode      = scene.BlendMode
	BorderStyle    = scene.BorderSubStyle
	MixSpace       = binding.MixSpace
	LookSpec       = binding.LookSpec
	LookChannel    = binding.LookChannel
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
	DefaultLookSpec   = binding.DefaultLookSpec
)

const (
	MixOklab  = binding.MixOklab
	MixSRGB   = binding.MixSRGB
	MixLinear = binding.MixLinear

	BlendNormal   = scene.BlendNormal
	BlendMultiply = scene.BlendMultiply
	BlendScreen   = scene.BlendScreen
	BlendOverlay  = scene.BlendOverlay

	BorderSolid  = scene.BorderSolid
	BorderDashed = scene.BorderDashed
	BorderDotted = scene.BorderDotted
	BorderDouble = scene.BorderDouble

	TextAlignStart  = text.Start
	TextAlignCenter = text.Center
	TextAlignEnd    = text.End
	TextAlignLeft   = text.Left
	TextAlignRight  = text.Right
)
