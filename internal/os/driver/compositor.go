package driver

import "github.com/ekesti/etch/gfx/scene"

type (
	CompositorLayerKind  = scene.CompositorLayerKind
	CompositorLayerFlags = scene.CompositorLayerFlags
	CompositorLayer      = scene.CompositorLayer
	CompositorHost       = scene.CompositorHost
	CompositorState      = scene.CompositorState
)

const (
	CompositorVibrancy   = scene.CompositorVibrancy
	CompositorNativeView = scene.CompositorNativeView
	CompositorVideo      = scene.CompositorVideo
	CompositorIdleAnim   = scene.CompositorIdleAnim

	CompositorFlagClipped     = scene.CompositorFlagClipped
	CompositorFlagInteractive = scene.CompositorFlagInteractive
	CompositorFlagOpaque      = scene.CompositorFlagOpaque
	CompositorFlagRounded     = scene.CompositorFlagRounded
)

// CompositorLayersEqual reports whether a and b describe identical layer lists.
func CompositorLayersEqual(a, b []CompositorLayer) bool { return scene.CompositorLayersEqual(a, b) }
