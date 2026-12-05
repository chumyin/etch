//go:build linux && !android && (amd64 || arm64)

package linux

// Wayland protocol request/event opcodes and bitmasks shared across the
// window and chrome modules. Indices match the wl_interface tables in wl_ffi.go.
const (
	// Common destroy request opcode on standard Wayland/XDG objects.
	wlOpDestroy = 0

	// wl_display requests.
	wlDisplaySync = 0

	// wl_compositor requests.
	wlCompositorCreateSurface = 0
	wlCompositorCreateRegion  = 1

	// wl_region requests.
	wlRegionAdd = 1

	// wl_surface requests.
	wlSurfaceFrame           = 3
	wlSurfaceSetOpaqueRegion = 4
	wlSurfaceSetInputRegion  = 5
	wlSurfaceSetBufferScale  = 8

	// wl_subcompositor / wl_subsurface requests.
	wlSubcompositorGetSubsurface = 1
	wlSubsurfaceSetPosition      = 1
	wlSubsurfaceSetDesync        = 5

	// wp_viewporter / wp_viewport requests.
	wpViewporterGetViewport  = 1
	wpViewportSetDestination = 2

	// wp_fractional_scale_manager_v1 requests.
	wpFractionalScaleMgrGetScale = 1

	// xdg_wm_base requests.
	xdgWmBaseCreatePositioner = 1
	xdgWmBaseGetXdgSurface    = 2

	// xdg_positioner requests & constraint_adjustment flags.
	xdgPositionerSetSize                 = 1
	xdgPositionerSetAnchorRect           = 2
	xdgPositionerSetAnchor               = 3
	xdgPositionerSetGravity              = 4
	xdgPositionerSetConstraintAdjustment = 5
	xdgPositionerSetOffset               = 6

	xdgConstraintSlideX  = 1 << 0
	xdgConstraintSlideY  = 1 << 1
	xdgConstraintFlipX   = 1 << 2
	xdgConstraintFlipY   = 1 << 3
	xdgConstraintResizeX = 1 << 4
	xdgConstraintResizeY = 1 << 5
	xdgConstraintAll     = xdgConstraintSlideX | xdgConstraintSlideY |
		xdgConstraintFlipX | xdgConstraintFlipY |
		xdgConstraintResizeX | xdgConstraintResizeY
	xdgConstraintSubmenu = xdgConstraintSlideY | xdgConstraintFlipX | xdgConstraintFlipY | xdgConstraintResizeY

	// xdg_surface requests & events.
	xdgSurfaceGetToplevel       = 1
	xdgSurfaceGetPopup          = 2
	xdgSurfaceSetWindowGeometry = 3
	xdgSurfaceAckConfigure      = 4
	xdgSurfaceEvConfigure       = 0

	// xdg_toplevel requests & events.
	xdgToplevelSetParent       = 1
	xdgToplevelSetTitle        = 2
	xdgToplevelSetAppID        = 3
	xdgToplevelShowWindowMenu  = 4
	xdgToplevelMove            = 5
	xdgToplevelResize          = 6
	xdgToplevelSetMaxSize      = 7
	xdgToplevelSetMinSize      = 8
	xdgToplevelSetMaximized    = 9
	xdgToplevelUnsetMaximized  = 10
	xdgToplevelSetFullscreen   = 11
	xdgToplevelUnsetFullscreen = 12
	xdgToplevelSetMinimized    = 13
	xdgToplevelEvConfigure     = 0
	xdgToplevelEvClose         = 1

	// xdg_popup requests & events.
	xdgPopupGrab        = 1
	xdgPopupReposition  = 2
	xdgPopupEvConfigure = 0
	xdgPopupEvDone      = 1

	// zxdg_decoration_manager_v1 / zxdg_toplevel_decoration_v1.
	xdgDecorationMgrGet     = 1
	xdgDecorationSetMode    = 1
	xdgDecorationEvConfig   = 0
	xdgDecorationClientSide = 1
	xdgDecorationServerSide = 2

	// zxdg_exporter_v2 requests.
	xdgExporterExportToplevel = 1

	// zwlr_layer_shell_v1 / zwlr_layer_surface_v1 requests.
	layerShellGetLayerSurface    = 0
	layerSurfaceSetSize          = 0
	layerSurfaceSetAnchor        = 1
	layerSurfaceSetExclusiveZone = 2
	layerSurfaceSetMargin        = 3
	layerSurfaceSetKeyboardInter = 4
	layerSurfaceGetPopup         = 5
	layerSurfaceAckConfigure     = 6
	layerSurfaceDestroy          = 7
	layerAnchorTop               = 1 << 0
	layerAnchorBottom            = 1 << 1
	layerAnchorLeft              = 1 << 2
	layerAnchorRight             = 1 << 3
	layerAnchorTopLeft           = layerAnchorTop | layerAnchorLeft

	// xdg_toplevel::state values.
	xdgStateMaximized   = 1
	xdgStateFullscreen  = 2
	xdgStateResizing    = 3
	xdgStateActivated   = 4
	xdgStateTiledLeft   = 5
	xdgStateTiledRight  = 6
	xdgStateTiledTop    = 7
	xdgStateTiledBottom = 8
	xdgStateSuspended   = 9

	// xdg_toplevel::resize_edge values.
	xdgResizeEdgeNone        = 0
	xdgResizeEdgeTop         = 1
	xdgResizeEdgeBottom      = 2
	xdgResizeEdgeLeft        = 4
	xdgResizeEdgeTopLeft     = 5
	xdgResizeEdgeBottomLeft  = 6
	xdgResizeEdgeRight       = 8
	xdgResizeEdgeTopRight    = 9
	xdgResizeEdgeBottomRight = 10
)
