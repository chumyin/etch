//go:build linux && !android && (amd64 || arm64)

// Package linux implements the native Wayland backend for Etch using
// libwayland-client, libxkbcommon, epoll, and internal/os/linux/xdg (godbus).
package linux

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// C ABI definitions matching <wayland-util.h> on 64-bit Linux (amd64/arm64).
type wlMessage struct {
	name      uintptr
	signature uintptr
	types     uintptr
}

type wlInterface struct {
	name        uintptr
	version     int32
	methodCount int32
	methods     uintptr
	eventCount  int32
	_pad        int32
	events      uintptr
}

type wlArray struct {
	size  uintptr
	alloc uintptr
	data  uintptr
}

const (
	wlMarshalFlagDestroy = 1 << 0
)

// cArena allocates C-stable memory via anonymous mmap so Go's GC never moves
// or inspects wl_interface / wl_message / C-string pointers handed to
// libwayland-client.
type cArena struct {
	mem []byte
	off int
}

func newCArena(size int) (*cArena, error) {
	mem, err := unix.Mmap(-1, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
	if err != nil {
		return nil, err
	}
	return &cArena{mem: mem}, nil
}

func cptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func (a *cArena) allocPtr(n, align int) unsafe.Pointer {
	if align > 1 {
		a.off = (a.off + align - 1) &^ (align - 1)
	}
	if a.off+n > len(a.mem) {
		panic("wayland: cArena exhausted")
	}
	p := unsafe.Pointer(&a.mem[a.off])
	a.off += n
	return p
}

func (a *cArena) cstr(s string) uintptr {
	p := a.allocPtr(len(s)+1, 1)
	dst := unsafe.Slice((*byte)(p), len(s)+1)
	copy(dst, s)
	dst[len(s)] = 0
	return uintptr(p)
}

func (a *cArena) ptrArray(ptrs []uintptr) uintptr {
	if len(ptrs) == 0 {
		return 0
	}
	p := a.allocPtr(len(ptrs)*8, 8)
	dst := unsafe.Slice((*uintptr)(p), len(ptrs))
	copy(dst, ptrs)
	return uintptr(p)
}

func (a *cArena) messages(specs []msgSpec) uintptr {
	if len(specs) == 0 {
		return 0
	}
	const msgSize = int(unsafe.Sizeof(wlMessage{}))
	p := a.allocPtr(len(specs)*msgSize, 8)
	dst := unsafe.Slice((*wlMessage)(p), len(specs))
	for i, s := range specs {
		var typesPtr uintptr
		if len(s.types) > 0 {
			ptrs := make([]uintptr, len(s.types))
			for j, tp := range s.types {
				if tp != nil {
					ptrs[j] = *tp
				}
			}
			typesPtr = a.ptrArray(ptrs)
		}
		dst[i] = wlMessage{
			name:      a.cstr(s.name),
			signature: a.cstr(s.sig),
			types:     typesPtr,
		}
	}
	return uintptr(p)
}

type msgSpec struct {
	name  string
	sig   string
	types []*uintptr
}

func (a *cArena) reserveInterface() uintptr {
	return uintptr(a.allocPtr(int(unsafe.Sizeof(wlInterface{})), 8))
}

func (a *cArena) fillInterface(dst uintptr, name string, version int32, reqs, evs []msgSpec) {
	iface := (*wlInterface)(cptr(dst))
	iface.name = a.cstr(name)
	iface.version = version
	iface.methodCount = int32(len(reqs))
	iface.methods = a.messages(reqs)
	iface.eventCount = int32(len(evs))
	iface.events = a.messages(evs)
}

// wlLib holds dynamically loaded libwayland-client functions and all core +
// extension wl_interface pointers.
type wlLib struct {
	handle uintptr
	arena  *cArena

	displayConnect         func(name *byte) uintptr
	displayDisconnect      func(display uintptr)
	displayGetFd           func(display uintptr) int32
	displayFlush           func(display uintptr) int32
	displayRoundtrip       func(display uintptr) int32
	displayDispatchPending func(display uintptr) int32
	displayPrepareRead     func(display uintptr) int32
	displayCancelRead      func(display uintptr)
	displayReadEvents      func(display uintptr) int32
	displayGetError        func(display uintptr) int32

	proxyMarshalArrayFlags func(proxy uintptr, opcode uint32, iface uintptr, version, flags uint32, args unsafe.Pointer) uintptr
	proxyDestroy           func(proxy uintptr)
	proxyAddDispatcher     func(proxy, dispatcher, dispData, userData uintptr) int32
	proxyGetVersion        func(proxy uintptr) uint32
	proxyGetID             func(proxy uintptr) uint32

	// Core wl_interface* exported by libwayland-client.so.0.
	ifaceRegistry          uintptr
	ifaceCallback          uintptr
	ifaceCompositor        uintptr
	ifaceSubcompositor     uintptr
	ifaceSubsurface        uintptr
	ifaceShm               uintptr
	ifaceShmPool           uintptr
	ifaceBuffer            uintptr
	ifaceSurface           uintptr
	ifaceRegion            uintptr
	ifaceSeat              uintptr
	ifacePointer           uintptr
	ifaceKeyboard          uintptr
	ifaceTouch             uintptr
	ifaceOutput            uintptr
	ifaceDataDeviceManager uintptr
	ifaceDataDevice        uintptr
	ifaceDataSource        uintptr
	ifaceDataOffer         uintptr

	// Extension wl_interface* constructed in arena.
	ifaceXdgWmBase             uintptr
	ifaceXdgPositioner         uintptr
	ifaceXdgSurface            uintptr
	ifaceXdgToplevel           uintptr
	ifaceXdgPopup              uintptr
	ifaceXdgDecorationManager  uintptr
	ifaceXdgToplevelDecoration uintptr
	ifaceFractionalScaleMgr    uintptr
	ifaceFractionalScale       uintptr
	ifaceViewporter            uintptr
	ifaceViewport              uintptr
	ifaceCursorShapeManager    uintptr
	ifaceCursorShapeDevice     uintptr
	ifaceXdgActivation         uintptr
	ifaceXdgActivationToken    uintptr
	ifaceXdgExporterV2         uintptr
	ifaceXdgExportedV2         uintptr
	ifaceTextInputManagerV3    uintptr
	ifaceTextInputV3           uintptr
	ifaceXdgOutputManager      uintptr
	ifaceXdgOutput             uintptr
	ifaceLayerShell            uintptr
	ifaceLayerSurface          uintptr
	ifaceDataControlManager    uintptr
	ifaceDataControlDevice     uintptr
	ifaceDataControlSource     uintptr
	ifaceDataControlOffer      uintptr
	ifaceExtDataControlManager uintptr
	ifaceExtDataControlDevice  uintptr
	ifaceExtDataControlSource  uintptr
	ifaceExtDataControlOffer   uintptr
}

var (
	wlOnce   sync.Once
	wlGlobal *wlLib
	wlErr    error

	wlDispatchCB uintptr
	wlDispatchMu sync.RWMutex
	wlHandlers   = map[uintptr]func(opcode uint32, args []uint64){}
)

func loadWayland() (*wlLib, error) {
	wlOnce.Do(func() {
		wlGlobal, wlErr = initWaylandLib()
	})
	return wlGlobal, wlErr
}

func initWaylandLib() (*wlLib, error) {
	var h uintptr
	var err error
	for _, name := range []string{"libwayland-client.so.0", "libwayland-client.so"} {
		if h, err = purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("wayland: cannot load libwayland-client.so.0: %w", err)
	}

	arena, err := newCArena(64 * 1024)
	if err != nil {
		return nil, fmt.Errorf("wayland: mmap interface arena: %w", err)
	}

	w := &wlLib{handle: h, arena: arena}
	purego.RegisterLibFunc(&w.displayConnect, h, "wl_display_connect")
	purego.RegisterLibFunc(&w.displayDisconnect, h, "wl_display_disconnect")
	purego.RegisterLibFunc(&w.displayGetFd, h, "wl_display_get_fd")
	purego.RegisterLibFunc(&w.displayFlush, h, "wl_display_flush")
	purego.RegisterLibFunc(&w.displayRoundtrip, h, "wl_display_roundtrip")
	purego.RegisterLibFunc(&w.displayDispatchPending, h, "wl_display_dispatch_pending")
	purego.RegisterLibFunc(&w.displayPrepareRead, h, "wl_display_prepare_read")
	purego.RegisterLibFunc(&w.displayCancelRead, h, "wl_display_cancel_read")
	purego.RegisterLibFunc(&w.displayReadEvents, h, "wl_display_read_events")
	purego.RegisterLibFunc(&w.displayGetError, h, "wl_display_get_error")
	purego.RegisterLibFunc(&w.proxyMarshalArrayFlags, h, "wl_proxy_marshal_array_flags")
	purego.RegisterLibFunc(&w.proxyDestroy, h, "wl_proxy_destroy")
	purego.RegisterLibFunc(&w.proxyAddDispatcher, h, "wl_proxy_add_dispatcher")
	purego.RegisterLibFunc(&w.proxyGetVersion, h, "wl_proxy_get_version")
	purego.RegisterLibFunc(&w.proxyGetID, h, "wl_proxy_get_id")

	coreSyms := []struct {
		dst *uintptr
		sym string
	}{
		{&w.ifaceRegistry, "wl_registry_interface"},
		{&w.ifaceCallback, "wl_callback_interface"},
		{&w.ifaceCompositor, "wl_compositor_interface"},
		{&w.ifaceSubcompositor, "wl_subcompositor_interface"},
		{&w.ifaceSubsurface, "wl_subsurface_interface"},
		{&w.ifaceShm, "wl_shm_interface"},
		{&w.ifaceShmPool, "wl_shm_pool_interface"},
		{&w.ifaceBuffer, "wl_buffer_interface"},
		{&w.ifaceSurface, "wl_surface_interface"},
		{&w.ifaceRegion, "wl_region_interface"},
		{&w.ifaceSeat, "wl_seat_interface"},
		{&w.ifacePointer, "wl_pointer_interface"},
		{&w.ifaceKeyboard, "wl_keyboard_interface"},
		{&w.ifaceTouch, "wl_touch_interface"},
		{&w.ifaceOutput, "wl_output_interface"},
		{&w.ifaceDataDeviceManager, "wl_data_device_manager_interface"},
		{&w.ifaceDataDevice, "wl_data_device_interface"},
		{&w.ifaceDataSource, "wl_data_source_interface"},
		{&w.ifaceDataOffer, "wl_data_offer_interface"},
	}
	for _, s := range coreSyms {
		p, err := purego.Dlsym(h, s.sym)
		if err != nil {
			return nil, fmt.Errorf("wayland: missing symbol %s: %w", s.sym, err)
		}
		*s.dst = p
	}

	w.buildExtensionInterfaces()

	wlDispatchCB = purego.NewCallback(wlDispatcherTrampoline)
	return w, nil
}

func (w *wlLib) buildExtensionInterfaces() {
	a := w.arena
	// Reserve all extension interface structs up front so cross-references work.
	w.ifaceXdgWmBase = a.reserveInterface()
	w.ifaceXdgPositioner = a.reserveInterface()
	w.ifaceXdgSurface = a.reserveInterface()
	w.ifaceXdgToplevel = a.reserveInterface()
	w.ifaceXdgPopup = a.reserveInterface()
	w.ifaceXdgDecorationManager = a.reserveInterface()
	w.ifaceXdgToplevelDecoration = a.reserveInterface()
	w.ifaceFractionalScaleMgr = a.reserveInterface()
	w.ifaceFractionalScale = a.reserveInterface()
	w.ifaceViewporter = a.reserveInterface()
	w.ifaceViewport = a.reserveInterface()
	w.ifaceCursorShapeManager = a.reserveInterface()
	w.ifaceCursorShapeDevice = a.reserveInterface()
	w.ifaceXdgActivation = a.reserveInterface()
	w.ifaceXdgActivationToken = a.reserveInterface()
	w.ifaceXdgExporterV2 = a.reserveInterface()
	w.ifaceXdgExportedV2 = a.reserveInterface()
	w.ifaceTextInputManagerV3 = a.reserveInterface()
	w.ifaceTextInputV3 = a.reserveInterface()
	w.ifaceXdgOutputManager = a.reserveInterface()
	w.ifaceXdgOutput = a.reserveInterface()
	w.ifaceLayerShell = a.reserveInterface()
	w.ifaceLayerSurface = a.reserveInterface()
	w.ifaceDataControlManager = a.reserveInterface()
	w.ifaceDataControlDevice = a.reserveInterface()
	w.ifaceDataControlSource = a.reserveInterface()
	w.ifaceDataControlOffer = a.reserveInterface()
	w.ifaceExtDataControlManager = a.reserveInterface()
	w.ifaceExtDataControlDevice = a.reserveInterface()
	w.ifaceExtDataControlSource = a.reserveInterface()
	w.ifaceExtDataControlOffer = a.reserveInterface()

	// xdg_wm_base v6
	a.fillInterface(w.ifaceXdgWmBase, "xdg_wm_base", 6,
		[]msgSpec{
			{"destroy", "", nil},
			{"create_positioner", "n", []*uintptr{&w.ifaceXdgPositioner}},
			{"get_xdg_surface", "no", []*uintptr{&w.ifaceXdgSurface, &w.ifaceSurface}},
			{"pong", "u", []*uintptr{nil}},
		},
		[]msgSpec{
			{"ping", "u", []*uintptr{nil}},
		},
	)

	// xdg_positioner v6
	a.fillInterface(w.ifaceXdgPositioner, "xdg_positioner", 6,
		[]msgSpec{
			{"destroy", "", nil},
			{"set_size", "ii", []*uintptr{nil, nil}},
			{"set_anchor_rect", "iiii", []*uintptr{nil, nil, nil, nil}},
			{"set_anchor", "u", []*uintptr{nil}},
			{"set_gravity", "u", []*uintptr{nil}},
			{"set_constraint_adjustment", "u", []*uintptr{nil}},
			{"set_offset", "ii", []*uintptr{nil, nil}},
			{"set_reactive", "3", nil},
			{"set_parent_size", "3ii", []*uintptr{nil, nil}},
			{"set_parent_configure", "3u", []*uintptr{nil}},
		},
		nil,
	)

	// xdg_surface v6
	a.fillInterface(w.ifaceXdgSurface, "xdg_surface", 6,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_toplevel", "n", []*uintptr{&w.ifaceXdgToplevel}},
			{"get_popup", "n?oo", []*uintptr{&w.ifaceXdgPopup, &w.ifaceXdgSurface, &w.ifaceXdgPositioner}},
			{"set_window_geometry", "iiii", []*uintptr{nil, nil, nil, nil}},
			{"ack_configure", "u", []*uintptr{nil}},
		},
		[]msgSpec{
			{"configure", "u", []*uintptr{nil}},
		},
	)

	// xdg_toplevel v6
	a.fillInterface(w.ifaceXdgToplevel, "xdg_toplevel", 6,
		[]msgSpec{
			{"destroy", "", nil},
			{"set_parent", "?o", []*uintptr{&w.ifaceXdgToplevel}},
			{"set_title", "s", []*uintptr{nil}},
			{"set_app_id", "s", []*uintptr{nil}},
			{"show_window_menu", "ouii", []*uintptr{&w.ifaceSeat, nil, nil, nil}},
			{"move", "ou", []*uintptr{&w.ifaceSeat, nil}},
			{"resize", "ouu", []*uintptr{&w.ifaceSeat, nil, nil}},
			{"set_max_size", "ii", []*uintptr{nil, nil}},
			{"set_min_size", "ii", []*uintptr{nil, nil}},
			{"set_maximized", "", nil},
			{"unset_maximized", "", nil},
			{"set_fullscreen", "?o", []*uintptr{&w.ifaceOutput}},
			{"unset_fullscreen", "", nil},
			{"set_minimized", "", nil},
		},
		[]msgSpec{
			{"configure", "iia", []*uintptr{nil, nil, nil}},
			{"close", "", nil},
			{"configure_bounds", "4ii", []*uintptr{nil, nil}},
			{"wm_capabilities", "5a", []*uintptr{nil}},
		},
	)

	// xdg_popup v6
	a.fillInterface(w.ifaceXdgPopup, "xdg_popup", 6,
		[]msgSpec{
			{"destroy", "", nil},
			{"grab", "ou", []*uintptr{&w.ifaceSeat, nil}},
			{"reposition", "3ou", []*uintptr{&w.ifaceXdgPositioner, nil}},
		},
		[]msgSpec{
			{"configure", "iiii", []*uintptr{nil, nil, nil, nil}},
			{"popup_done", "", nil},
			{"repositioned", "3u", []*uintptr{nil}},
		},
	)

	// zxdg_decoration_manager_v1 v1
	a.fillInterface(w.ifaceXdgDecorationManager, "zxdg_decoration_manager_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_toplevel_decoration", "no", []*uintptr{&w.ifaceXdgToplevelDecoration, &w.ifaceXdgToplevel}},
		},
		nil,
	)

	// zxdg_toplevel_decoration_v1 v1
	a.fillInterface(w.ifaceXdgToplevelDecoration, "zxdg_toplevel_decoration_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"set_mode", "u", []*uintptr{nil}},
			{"unset_mode", "", nil},
		},
		[]msgSpec{
			{"configure", "u", []*uintptr{nil}},
		},
	)

	// wp_fractional_scale_manager_v1 v1
	a.fillInterface(w.ifaceFractionalScaleMgr, "wp_fractional_scale_manager_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_fractional_scale", "no", []*uintptr{&w.ifaceFractionalScale, &w.ifaceSurface}},
		},
		nil,
	)

	// wp_fractional_scale_v1 v1
	a.fillInterface(w.ifaceFractionalScale, "wp_fractional_scale_v1", 1,
		[]msgSpec{{"destroy", "", nil}},
		[]msgSpec{{"preferred_scale", "u", []*uintptr{nil}}},
	)

	// wp_viewporter v1
	a.fillInterface(w.ifaceViewporter, "wp_viewporter", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_viewport", "no", []*uintptr{&w.ifaceViewport, &w.ifaceSurface}},
		},
		nil,
	)

	// wp_viewport v1
	a.fillInterface(w.ifaceViewport, "wp_viewport", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"set_source", "ffff", []*uintptr{nil, nil, nil, nil}},
			{"set_destination", "ii", []*uintptr{nil, nil}},
		},
		nil,
	)

	// wp_cursor_shape_manager_v1 v1
	a.fillInterface(w.ifaceCursorShapeManager, "wp_cursor_shape_manager_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_pointer", "no", []*uintptr{&w.ifaceCursorShapeDevice, &w.ifacePointer}},
			{"get_tablet_tool_v2", "no", []*uintptr{&w.ifaceCursorShapeDevice, nil}},
		},
		nil,
	)

	// wp_cursor_shape_device_v1 v1
	a.fillInterface(w.ifaceCursorShapeDevice, "wp_cursor_shape_device_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"set_shape", "uu", []*uintptr{nil, nil}},
		},
		nil,
	)

	// xdg_activation_v1 v1
	a.fillInterface(w.ifaceXdgActivation, "xdg_activation_v1", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_activation_token", "n", []*uintptr{&w.ifaceXdgActivationToken}},
			{"activate", "so", []*uintptr{nil, &w.ifaceSurface}},
		},
		nil,
	)

	// xdg_activation_token_v1 v1
	a.fillInterface(w.ifaceXdgActivationToken, "xdg_activation_token_v1", 1,
		[]msgSpec{
			{"set_serial", "uo", []*uintptr{nil, &w.ifaceSeat}},
			{"set_app_id", "s", []*uintptr{nil}},
			{"set_surface", "o", []*uintptr{&w.ifaceSurface}},
			{"commit", "", nil},
			{"destroy", "", nil},
		},
		[]msgSpec{
			{"done", "s", []*uintptr{nil}},
		},
	)

	// zxdg_exporter_v2 v1
	a.fillInterface(w.ifaceXdgExporterV2, "zxdg_exporter_v2", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"export_toplevel", "no", []*uintptr{&w.ifaceXdgExportedV2, &w.ifaceSurface}},
		},
		nil,
	)

	// zxdg_exported_v2 v1
	a.fillInterface(w.ifaceXdgExportedV2, "zxdg_exported_v2", 1,
		[]msgSpec{{"destroy", "", nil}},
		[]msgSpec{{"handle", "s", []*uintptr{nil}}},
	)

	// zwp_text_input_manager_v3 v1
	a.fillInterface(w.ifaceTextInputManagerV3, "zwp_text_input_manager_v3", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_text_input", "no", []*uintptr{&w.ifaceTextInputV3, &w.ifaceSeat}},
		},
		nil,
	)

	// zwp_text_input_v3 v1
	a.fillInterface(w.ifaceTextInputV3, "zwp_text_input_v3", 1,
		[]msgSpec{
			{"destroy", "", nil},
			{"enable", "", nil},
			{"disable", "", nil},
			{"set_surrounding_text", "sii", []*uintptr{nil, nil, nil}},
			{"set_text_change_cause", "u", []*uintptr{nil}},
			{"set_content_type", "uu", []*uintptr{nil, nil}},
			{"set_cursor_rectangle", "iiii", []*uintptr{nil, nil, nil, nil}},
			{"commit", "", nil},
		},
		[]msgSpec{
			{"enter", "o", []*uintptr{&w.ifaceSurface}},
			{"leave", "o", []*uintptr{&w.ifaceSurface}},
			{"preedit_string", "?sii", []*uintptr{nil, nil, nil}},
			{"commit_string", "?s", []*uintptr{nil}},
			{"delete_surrounding_text", "uu", []*uintptr{nil, nil}},
			{"done", "u", []*uintptr{nil}},
		},
	)

	// zxdg_output_manager_v1 v3
	a.fillInterface(w.ifaceXdgOutputManager, "zxdg_output_manager_v1", 3,
		[]msgSpec{
			{"destroy", "", nil},
			{"get_xdg_output", "no", []*uintptr{&w.ifaceXdgOutput, &w.ifaceOutput}},
		},
		nil,
	)

	// zxdg_output_v1 v3
	a.fillInterface(w.ifaceXdgOutput, "zxdg_output_v1", 3,
		[]msgSpec{{"destroy", "", nil}},
		[]msgSpec{
			{"logical_position", "ii", []*uintptr{nil, nil}},
			{"logical_size", "ii", []*uintptr{nil, nil}},
			{"done", "", nil},
			{"name", "2s", []*uintptr{nil}},
			{"description", "2s", []*uintptr{nil}},
		},
	)

	// zwlr_layer_shell_v1 v4
	a.fillInterface(w.ifaceLayerShell, "zwlr_layer_shell_v1", 4,
		[]msgSpec{
			{"get_layer_surface", "no?ous", []*uintptr{&w.ifaceLayerSurface, &w.ifaceSurface, &w.ifaceOutput, nil, nil}},
			{"destroy", "3", nil},
		},
		nil,
	)

	// zwlr_layer_surface_v1 v4
	a.fillInterface(w.ifaceLayerSurface, "zwlr_layer_surface_v1", 4,
		[]msgSpec{
			{"set_size", "uu", []*uintptr{nil, nil}},
			{"set_anchor", "u", []*uintptr{nil}},
			{"set_exclusive_zone", "i", []*uintptr{nil}},
			{"set_margin", "iiii", []*uintptr{nil, nil, nil, nil}},
			{"set_keyboard_interactivity", "u", []*uintptr{nil}},
			{"get_popup", "o", []*uintptr{&w.ifaceXdgPopup}},
			{"ack_configure", "u", []*uintptr{nil}},
			{"destroy", "", nil},
			{"set_layer", "2u", []*uintptr{nil}},
		},
		[]msgSpec{
			{"configure", "uuu", []*uintptr{nil, nil, nil}},
			{"closed", "", nil},
		},
	)

	// zwlr_data_control_manager_v1 v2
	a.fillInterface(w.ifaceDataControlManager, "zwlr_data_control_manager_v1", 2,
		[]msgSpec{
			{"create_data_source", "n", []*uintptr{&w.ifaceDataControlSource}},
			{"get_data_device", "no", []*uintptr{&w.ifaceDataControlDevice, &w.ifaceSeat}},
			{"destroy", "", nil},
		},
		nil,
	)

	// zwlr_data_control_device_v1 v2
	a.fillInterface(w.ifaceDataControlDevice, "zwlr_data_control_device_v1", 2,
		[]msgSpec{
			{"set_selection", "?o", []*uintptr{&w.ifaceDataControlSource}},
			{"destroy", "", nil},
			{"set_primary_selection", "2?o", []*uintptr{&w.ifaceDataControlSource}},
		},
		[]msgSpec{
			{"data_offer", "n", []*uintptr{&w.ifaceDataControlOffer}},
			{"selection", "?o", []*uintptr{&w.ifaceDataControlOffer}},
			{"finished", "", nil},
			{"primary_selection", "2?o", []*uintptr{&w.ifaceDataControlOffer}},
		},
	)

	// zwlr_data_control_source_v1 v1
	a.fillInterface(w.ifaceDataControlSource, "zwlr_data_control_source_v1", 1,
		[]msgSpec{
			{"offer", "s", []*uintptr{nil}},
			{"destroy", "", nil},
		},
		[]msgSpec{
			{"send", "sh", []*uintptr{nil, nil}},
			{"cancelled", "", nil},
		},
	)

	// zwlr_data_control_offer_v1 v1
	a.fillInterface(w.ifaceDataControlOffer, "zwlr_data_control_offer_v1", 1,
		[]msgSpec{
			{"receive", "sh", []*uintptr{nil, nil}},
			{"destroy", "", nil},
		},
		[]msgSpec{
			{"offer", "s", []*uintptr{nil}},
		},
	)

	// ext_data_control_manager_v1 v1 (standardized successor to zwlr_data_control_manager_v1)
	a.fillInterface(w.ifaceExtDataControlManager, "ext_data_control_manager_v1", 1,
		[]msgSpec{
			{"create_data_source", "n", []*uintptr{&w.ifaceExtDataControlSource}},
			{"get_data_device", "no", []*uintptr{&w.ifaceExtDataControlDevice, &w.ifaceSeat}},
			{"destroy", "", nil},
		},
		nil,
	)

	// ext_data_control_device_v1 v1
	a.fillInterface(w.ifaceExtDataControlDevice, "ext_data_control_device_v1", 1,
		[]msgSpec{
			{"set_selection", "?o", []*uintptr{&w.ifaceExtDataControlSource}},
			{"destroy", "", nil},
			{"set_primary_selection", "?o", []*uintptr{&w.ifaceExtDataControlSource}},
		},
		[]msgSpec{
			{"data_offer", "n", []*uintptr{&w.ifaceExtDataControlOffer}},
			{"selection", "?o", []*uintptr{&w.ifaceExtDataControlOffer}},
			{"finished", "", nil},
			{"primary_selection", "?o", []*uintptr{&w.ifaceExtDataControlOffer}},
		},
	)

	// ext_data_control_source_v1 v1
	a.fillInterface(w.ifaceExtDataControlSource, "ext_data_control_source_v1", 1,
		[]msgSpec{
			{"offer", "s", []*uintptr{nil}},
			{"destroy", "", nil},
		},
		[]msgSpec{
			{"send", "sh", []*uintptr{nil, nil}},
			{"cancelled", "", nil},
		},
	)

	// ext_data_control_offer_v1 v1
	a.fillInterface(w.ifaceExtDataControlOffer, "ext_data_control_offer_v1", 1,
		[]msgSpec{
			{"receive", "sh", []*uintptr{nil, nil}},
			{"destroy", "", nil},
		},
		[]msgSpec{
			{"offer", "s", []*uintptr{nil}},
		},
	)
}

func wlDispatcherTrampoline(impl, target uintptr, opcode uint32, message, argsPtr uintptr) int32 {
	wlDispatchMu.RLock()
	fn := wlHandlers[target]
	wlDispatchMu.RUnlock()
	if fn == nil {
		return 0
	}
	var args []uint64
	if argsPtr != 0 {
		// Maximum Wayland event argument count across all bound protocols is 10.
		args = unsafe.Slice((*uint64)(cptr(argsPtr)), 12)
	}
	fn(opcode, args)
	return 0
}

func (w *wlLib) listen(proxy uintptr, fn func(opcode uint32, args []uint64)) {
	if proxy == 0 {
		return
	}
	wlDispatchMu.Lock()
	wlHandlers[proxy] = fn
	wlDispatchMu.Unlock()
	w.proxyAddDispatcher(proxy, wlDispatchCB, 0, 0)
}

func (w *wlLib) unlisten(proxy uintptr) {
	if proxy == 0 {
		return
	}
	wlDispatchMu.Lock()
	delete(wlHandlers, proxy)
	wlDispatchMu.Unlock()
}

func (w *wlLib) destroyProxy(proxy uintptr) {
	if proxy == 0 {
		return
	}
	w.unlisten(proxy)
	w.proxyDestroy(proxy)
}

func (w *wlLib) marshal(proxy uintptr, opcode uint32, iface uintptr, version, flags uint32, args ...uint64) uintptr {
	var buf [12]uint64
	copy(buf[:], args)
	var ap unsafe.Pointer
	if len(args) > 0 {
		ap = unsafe.Pointer(&buf[0])
	}
	return w.proxyMarshalArrayFlags(proxy, opcode, iface, version, flags, ap)
}

// call sends a void Wayland request using proxy's negotiated version.
func (w *wlLib) call(proxy uintptr, opcode uint32, args ...uint64) {
	w.marshal(proxy, opcode, 0, w.proxyGetVersion(proxy), 0, args...)
}

// create sends a constructor Wayland request whose first argument is new_id,
// inheriting proxy's negotiated version.
func (w *wlLib) create(proxy uintptr, opcode uint32, iface uintptr, args ...uint64) uintptr {
	var buf [12]uint64
	copy(buf[1:], args)
	return w.proxyMarshalArrayFlags(proxy, opcode, iface, w.proxyGetVersion(proxy), 0, unsafe.Pointer(&buf[0]))
}

func (w *wlLib) sync(display uintptr) uintptr {
	return w.create(display, wlDisplaySync, w.ifaceCallback)
}

func (w *wlLib) commit(surface uintptr) {
	w.call(surface, 6 /* WL_SURFACE_COMMIT */)
}

func (w *wlLib) unmap(display, surface uintptr) {
	w.call(surface, 1 /* WL_SURFACE_ATTACH */, 0, 0, 0)
	w.commit(surface)
	w.displayFlush(display)
}

// releaseV3 destroys a Wayland proxy that gained a `release` request in v3
// (wl_pointer, wl_keyboard, wl_touch, wl_output).
func (w *wlLib) releaseV3(proxy uintptr, releaseOp uint32) {
	if proxy == 0 {
		return
	}
	if w.proxyGetVersion(proxy) >= 3 {
		w.marshalDestroy(proxy, releaseOp)
	} else {
		w.destroyProxy(proxy)
	}
}

func (w *wlLib) marshalDestroy(proxy uintptr, opcode uint32) {
	if proxy == 0 {
		return
	}
	w.unlisten(proxy)
	w.marshal(proxy, opcode, 0, w.proxyGetVersion(proxy), wlMarshalFlagDestroy)
}

func (w *wlLib) marshalStr(proxy uintptr, opcode uint32, s string, extra ...uint64) {
	cs := cstring(s)
	var pin runtime.Pinner
	pin.Pin(&cs[0])
	defer pin.Unpin()
	var buf [12]uint64
	buf[0] = uint64(uintptr(unsafe.Pointer(&cs[0])))
	copy(buf[1:], extra)
	w.proxyMarshalArrayFlags(proxy, opcode, 0, w.proxyGetVersion(proxy), 0, unsafe.Pointer(&buf[0]))
}

func (w *wlLib) bindGlobal(registry uintptr, name uint32, ifaceName string, iface uintptr, version uint32) uintptr {
	if iface != 0 {
		if maxVer := uint32((*wlInterface)(cptr(iface)).version); maxVer > 0 && version > maxVer {
			version = maxVer
		}
	}
	cs := cstring(ifaceName)
	var pin runtime.Pinner
	pin.Pin(&cs[0])
	defer pin.Unpin()
	return w.marshal(registry, 0 /* WL_REGISTRY_BIND */, iface, version, 0,
		uint64(name),
		uint64(uintptr(unsafe.Pointer(&cs[0]))),
		uint64(version),
		0, // new_id slot filled by libwayland-client
	)
}

// Helper conversions for wl_argument entries.
func argI32(v uint64) int32     { return int32(v) }
func argU32(v uint64) uint32    { return uint32(v) }
func argPtr(v uint64) uintptr   { return uintptr(v) }
func argFixed(v uint64) float64 { return float64(int32(v)) / 256.0 }
func fixedArg(v float64) uint64 { return uint64(uint32(int32(v * 256.0))) }
func int32Arg(v int32) uint64   { return uint64(uint32(v)) }
func cstring(s string) []byte   { b := make([]byte, len(s)+1); copy(b, s); return b }

func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := cptr(p)
	n := 0
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

func readWLArrayU32(p uintptr) []uint32 {
	if p == 0 {
		return nil
	}
	arr := (*wlArray)(cptr(p))
	if arr.data == 0 || arr.size < 4 {
		return nil
	}
	n := int(arr.size / 4)
	src := unsafe.Slice((*uint32)(cptr(arr.data)), n)
	out := make([]uint32, n)
	copy(out, src)
	return out
}
