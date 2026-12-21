package driver

import "ekesti.dev/etch/internal/gfx/scene"

type (
	CompositorLayerKind  = scene.CompositorLayerKind
	CompositorLayerFlags = scene.CompositorLayerFlags
	CompositorLayer      = scene.CompositorLayer
)

const (
	CompositorVibrancy   = scene.CompositorVibrancy
	CompositorNativeView = scene.CompositorNativeView
	CompositorVideo      = scene.CompositorVideo
	CompositorIdleAnim   = scene.CompositorIdleAnim

	CompositorFlagClipped          = scene.CompositorFlagClipped
	CompositorFlagInteractive      = scene.CompositorFlagInteractive
	CompositorFlagOpaque           = scene.CompositorFlagOpaque
	CompositorFlagRounded          = scene.CompositorFlagRounded
	CompositorFlagGlassInteractive = scene.CompositorFlagGlassInteractive

	CompositorMaterialNone         = scene.CompositorMaterialNone
	CompositorMaterialGlassRegular = scene.CompositorMaterialGlassRegular
	CompositorMaterialGlassClear   = scene.CompositorMaterialGlassClear
)

// CompositorHost is an optional host extension supporting hybrid OS compositor tree promotion.
type CompositorHost interface {
	SyncCompositor(layers []CompositorLayer) bool
}

// CompositorLayersEqual reports whether a and b describe identical layer lists.
func CompositorLayersEqual(a, b []CompositorLayer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// CompositorState tracks the last committed compositor layer slice.
type CompositorState struct {
	layers []CompositorLayer
	synced bool
}

func (s *CompositorState) Sync(next []CompositorLayer) (changed bool) {
	if s.synced && CompositorLayersEqual(s.layers, next) {
		return false
	}
	if len(next) == 0 {
		s.layers = s.layers[:0]
		s.synced = true
		return true
	}
	if cap(s.layers) < len(next) {
		s.layers = make([]CompositorLayer, len(next))
	} else {
		s.layers = s.layers[:len(next)]
	}
	copy(s.layers, next)
	s.synced = true
	return true
}

func (s *CompositorState) Reset()                    { s.layers = s.layers[:0]; s.synced = false }
func (s *CompositorState) Layers() []CompositorLayer { return s.layers }
