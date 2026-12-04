package control

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// ProgressOpts configures a headless Progress indicator.
type ProgressOpts struct {
	Min           float64
	Max           float64
	Indeterminate bool
	Label         string
	ValueText     string
	TestID        string
	Description   string
}

// Progress creates a RoleProgress container handle with Min/Max/Now accessibility
// semantics. When Indeterminate is true, Now is set to Min - 1 per platform AT convention.
func Progress(c *ui.Ctx, value float64, opts ...ProgressOpts) ui.Handle {
	h := ui.Box(c)
	var o ProgressOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	minVal, maxVal := normalizeProgressBounds(o.Min, o.Max)
	now := clampFloat64(value, minVal, maxVal)
	if o.Indeterminate {
		now = minVal - 1
	}
	return h.Access(ui.Access{
		Role:        input.RoleProgress,
		Label:       o.Label,
		Value:       o.ValueText,
		Description: o.Description,
		TestID:      o.TestID,
		Min:         minVal,
		Max:         maxVal,
		Now:         now,
	})
}

// MeterStatus classifies a scalar gauge reading relative to optimum/low/high thresholds.
type MeterStatus uint8

const (
	MeterOptimum MeterStatus = iota
	MeterSuboptimum
	MeterCritical
)

// MeterOpts configures a headless scalar gauge (RoleMeter).
type MeterOpts struct {
	Min         float64
	Max         float64
	Low         float64
	High        float64
	Optimum     float64
	HasLow      bool
	HasHigh     bool
	HasOptimum  bool
	Label       string
	ValueText   string
	TestID      string
	Description string
}

// ClassifyMeter evaluates val against opts using HTML <meter> optimum-region rules.
func ClassifyMeter(val float64, opts MeterOpts) MeterStatus {
	minVal, maxVal := normalizeProgressBounds(opts.Min, opts.Max)
	v := clampFloat64(val, minVal, maxVal)

	low := minVal
	if opts.HasLow {
		low = clampFloat64(opts.Low, minVal, maxVal)
	}
	high := maxVal
	if opts.HasHigh {
		high = clampFloat64(opts.High, low, maxVal)
	}
	optimum := (minVal + maxVal) * 0.5
	if opts.HasOptimum {
		optimum = clampFloat64(opts.Optimum, minVal, maxVal)
	}

	switch {
	case optimum < low:
		if v < low {
			return MeterOptimum
		}
		if v <= high {
			return MeterSuboptimum
		}
		return MeterCritical
	case optimum > high:
		if v > high {
			return MeterOptimum
		}
		if v >= low {
			return MeterSuboptimum
		}
		return MeterCritical
	default:
		if v >= low && v <= high {
			return MeterOptimum
		}
		return MeterSuboptimum
	}
}

// Meter creates a RoleMeter container handle with clamped Min/Max/Now accessibility semantics.
func Meter(c *ui.Ctx, value float64, opts ...MeterOpts) ui.Handle {
	h := ui.Box(c)
	var o MeterOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	minVal, maxVal := normalizeProgressBounds(o.Min, o.Max)
	now := clampFloat64(value, minVal, maxVal)
	return h.Access(ui.Access{
		Role:        input.RoleMeter,
		Label:       o.Label,
		Value:       o.ValueText,
		Description: o.Description,
		TestID:      o.TestID,
		Min:         minVal,
		Max:         maxVal,
		Now:         now,
	})
}

func normalizeProgressBounds(minVal, maxVal float64) (float64, float64) {
	if minVal == 0 && maxVal == 0 {
		maxVal = 100
	}
	if maxVal < minVal {
		maxVal = minVal
	}
	return minVal, maxVal
}
