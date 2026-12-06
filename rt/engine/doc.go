// Package engine provides Etch's Tier 2 low-level L1 retained runtime, bridging
// L0 scene/GPU surfaces (Runtime, Surface) with hit-testing, motion stepping,
// expression bindings, frame pacing, and dev telemetry hooks.
//
// # Stability Tier (v1 SPI Boundary)
//
// Everyday applications use root package etch (Window, App) and package ui
// (BindSurface, View). Package rt/engine exposes direct surface orchestration
// for custom hosts, renderers, and headless harnesses; its option structs
// (RuntimeOptions, SurfaceOptions, Callbacks) expand additively with safe zero
// values across v1.x.
package engine
