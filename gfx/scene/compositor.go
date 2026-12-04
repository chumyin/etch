package scene

import (
	"github.com/ekesti/etch/gfx/geom"
	// CompositorLayerKind identifies the OS compositor promotion role of a layer.
)

type CompositorLayerKind uint8

const (
	// CompositorVibrancy promotes a native OS backdrop material (NSVisualEffectView / Mica / Acrylic).
	CompositorVibrancy CompositorLayerKind = iota
	// CompositorNativeView promotes an embedded native platform view (NSView / HWND / GtkWidget).
	CompositorNativeView
	// CompositorVideo promotes a zero-copy hardware video surface (IOSurface / DComp visual).
	CompositorVideo
	// CompositorIdleAnim promotes a simple OS-composited idle animation (e.g. breathing caret)
	// so the app can sleep at 0 CPU wakeups and 0 GPU frames.
	CompositorIdleAnim
)

// CompositorLayerFlags holds per-layer promotion hints.
type CompositorLayerFlags uint32

const (
	// CompositorFlagClipped indicates Clip restricts the visible portion of Rect.
	CompositorFlagClipped CompositorLayerFlags = 1 << iota
	// CompositorFlagInteractive allows pointer hit-testing to reach the promoted layer.
	CompositorFlagInteractive
	// CompositorFlagOpaque hints that the promoted layer has no transparent pixels.
	CompositorFlagOpaque
	// CompositorFlagRounded indicates ClipRadius > 0 requires corner clipping.
	CompositorFlagRounded
)

// CompositorLayer is a pointer-free descriptor of one promoted OS compositor layer.
// Flat slices of CompositorLayer are diffed against the previous frame with zero
// heap allocations when unchanged; hosts fall back to in-GPU rendering whenever
// a layer kind or clip geometry is unsupported.
type CompositorLayer struct {
	ID         uint32
	Kind       CompositorLayerKind
	_          [3]byte
	Flags      CompositorLayerFlags
	ZOrder     int32
	Opacity    float32
	ClipRadius float32
	Material   uint16
	_          uint16
	Handle     uintptr
	Rect       geom.RectF
	Clip       geom.RectF
}

// CompositorHost is an optional host extension supporting hybrid OS
// compositor tree promotion (native vibrancy, embedded views, hardware video,
// and OS-driven idle animations).
type CompositorHost interface {
	// SyncCompositor applies layers in paint order and returns true if the host
	// accepted native promotion. Returning false signals the caller to render
	// fallback layers in-GPU.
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

// CompositorState tracks the last committed compositor layer slice so hosts can
// short-circuit unchanged frames with zero allocations and zero OS calls.
type CompositorState struct {
	layers []CompositorLayer
	synced bool
}

// Sync compares next against the stored state. It returns changed=false without
// allocating when the layer list is identical to the previous committed frame.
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

// Reset clears committed state so the next Sync always reports changed=true.
func (s *CompositorState) Reset() {
	s.layers = s.layers[:0]
	s.synced = false
}

// Layers returns the currently committed slice (aliased until the next Sync).
func (s *CompositorState) Layers() []CompositorLayer { return s.layers }
