package ctl

import "github.com/ekesti/etch/internal/devparam"

// EnterDevParamBuild marks entry into an active UI build pass for Tier 0 live-patching.
func EnterDevParamBuild() {
	devparam.EnterBuild()
}

// ExitDevParamBuild marks exit from an active UI build pass for Tier 0 live-patching.
func ExitDevParamBuild() {
	devparam.ExitBuild()
}

// SuspendDevParamBuild temporarily clears active build tracking (e.g. inside ui.Use init)
// and returns the prior depth to pass back to RestoreDevParamBuild.
func SuspendDevParamBuild() int32 {
	return devparam.SuspendBuild()
}

// RestoreDevParamBuild restores build depth returned by SuspendDevParamBuild.
func RestoreDevParamBuild(prev int32) {
	devparam.RestoreBuild(prev)
}

// OnDevParamChange registers fn to run whenever Tier 0 DevParam overrides change.
func OnDevParamChange(fn func()) func() {
	return devparam.OnChange(fn)
}
