package ui

import (
	"github.com/ekesti/etch/rt/motion"
)

// Zero-cost type and preset aliases so everyday apps need only import ui.
type (
	TextStyle      = text.Style
	TextAlign      = text.Align
	SpringSpec     = motion.SpringSpec
	TransitionSpec = motion.TransitionSpec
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
