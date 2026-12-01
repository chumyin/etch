package platform

import "github.com/ekesti/etch/gfx/geom"

type (
	CompositorLayerKind  = geom.CompositorLayerKind
	CompositorLayerFlags = geom.CompositorLayerFlags
	CompositorLayer      = geom.CompositorLayer
	CompositorHost       = geom.CompositorHost
	CompositorState      = geom.CompositorState
)

const (
	CompositorVibrancy   = geom.CompositorVibrancy
	CompositorNativeView = geom.CompositorNativeView
	CompositorVideo      = geom.CompositorVideo
	CompositorIdleAnim   = geom.CompositorIdleAnim

	CompositorFlagClipped     = geom.CompositorFlagClipped
	CompositorFlagInteractive = geom.CompositorFlagInteractive
	CompositorFlagOpaque      = geom.CompositorFlagOpaque
	CompositorFlagRounded     = geom.CompositorFlagRounded
)

// CompositorLayersEqual reports whether a and b describe identical layer lists.
func CompositorLayersEqual(a, b []CompositorLayer) bool { return geom.CompositorLayersEqual(a, b) }
