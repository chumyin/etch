//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ekesti.dev/wlx"
	wlglobals "ekesti.dev/wlx/globals"
	"ekesti.dev/wlx/proto/core"
	"ekesti.dev/wlx/proto/wlr"
	"ekesti.dev/wlx/proto/wp"
	wlxdg "ekesti.dev/wlx/proto/xdg"
	"github.com/godbus/dbus/v5"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/internal/os/linux/xdg"
	"ekesti.dev/etch/sys/transfer"
)

func countReqs(fc *fakeCompositor, iface, name string, objID uint32) []fakeReq {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	var out []fakeReq
	for _, r := range fc.reqs {
		if (iface == "" || r.Iface == iface) && (name == "" || r.Name == name) && (objID == 0 || r.ObjID == objID) {
			out = append(out, r)
		}
	}
	return out
}

// --- Findings #2 & #10: Nested focusable flyouts preserve parent, deepest-first teardown, parent-grab check ---

func TestWindowAuditNestedFocusableFlyoutsPreserveParentAndOrder(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	topH := &stateWindowHandler{shouldClose: true}
	topIface, err := b.NewWindow(&driver.WindowOptions{Title: "Top", Width: 600, Height: 400, Surface: true}, topH)
	if err != nil {
		t.Fatalf("NewWindow top: %v", err)
	}
	top := topIface.(*window)
	roundtripOrFail(t, b)

	// Record a real interaction serial so focusable popups obtain explicit grabs.
	b.lastPressSerial = fc.nextSerial()

	aH := &stateWindowHandler{shouldClose: true}
	aIface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  top,
		Width:   220,
		Height:  180,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 10, Y: 10, Width: 40, Height: 24}, Focusable: true},
		Surface: true,
	}, aH)
	if err != nil {
		t.Fatalf("NewWindow flyout A: %v", err)
	}
	winA := aIface.(*window)
	roundtripOrFail(t, b)

	if !winA.hasGrab || winA.popupParent != top || winA.popupDepth() != 1 {
		t.Fatalf("flyout A state: hasGrab=%v parent=%v depth=%d, want (true, top, 1)", winA.hasGrab, winA.popupParent, winA.popupDepth())
	}

	// Open nested focusable flyout B parented to A: A MUST survive and B must grab.
	bH := &stateWindowHandler{shouldClose: true}
	bIface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  winA,
		Width:   180,
		Height:  140,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 200, Y: 10, Width: 20, Height: 24}, Focusable: true},
		Surface: true,
	}, bH)
	if err != nil {
		t.Fatalf("NewWindow nested flyout B: %v", err)
	}
	winB := bIface.(*window)
	roundtripOrFail(t, b)

	if winA.closed || winA.xdgPopup.IsZero() {
		t.Fatal("opening nested focusable flyout B destroyed its own parent flyout A")
	}
	if !winB.hasGrab || winB.popupParent != winA || winB.popupDepth() != 2 {
		t.Fatalf("flyout B state: hasGrab=%v parent=%v depth=%d, want (true, A, 2)", winB.hasGrab, winB.popupParent, winB.popupDepth())
	}
	if grabs := countReqs(fc, wlxdg.PopupInterface.Name, "grab", winB.xdgPopup.ID()); len(grabs) != 1 {
		t.Fatalf("flyout B grab count = %d, want 1", len(grabs))
	}

	// Open sibling focusable flyout C parented to A: B closes, A stays open, C sits on top of A.
	cH := &stateWindowHandler{shouldClose: true}
	cIface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  winA,
		Width:   160,
		Height:  120,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 200, Y: 40, Width: 20, Height: 24}, Focusable: true},
		Surface: true,
	}, cH)
	if err != nil {
		t.Fatalf("NewWindow sibling flyout C: %v", err)
	}
	winC := cIface.(*window)
	roundtripOrFail(t, b)

	if !winB.closed {
		t.Fatal("opening sibling flyout C did not close conflicting flyout B")
	}
	if winA.closed || winA.xdgPopup.IsZero() {
		t.Fatal("opening sibling flyout C destroyed parent flyout A")
	}
	if winC.popupParent != winA || !winC.hasGrab {
		t.Fatalf("flyout C state: parent=%v hasGrab=%v, want (A, true)", winC.popupParent, winC.hasGrab)
	}

	// Open unrelated focusable flyout D parented to top: must close C BEFORE A (deepest-first LIFO).
	dH := &stateWindowHandler{shouldClose: true}
	dIface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  top,
		Width:   190,
		Height:  130,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 120, Y: 10, Width: 40, Height: 24}, Focusable: true},
		Surface: true,
	}, dH)
	if err != nil {
		t.Fatalf("NewWindow unrelated flyout D: %v", err)
	}
	winD := dIface.(*window)
	roundtripOrFail(t, b)

	if !winC.closed || !winA.closed {
		t.Fatalf("expected C and A closed when opening unrelated D: C=%v A=%v", winC.closed, winA.closed)
	}
	if winD.closed || winD.xdgPopup.IsZero() {
		t.Fatal("flyout D did not stay alive")
	}
	fc.mu.Lock()
	stackLen := len(fc.popupStack)
	fc.mu.Unlock()
	if stackLen != 1 {
		t.Fatalf("popupStack len = %d, want 1", stackLen)
	}

	winD.Close()
	top.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

func TestWindowAuditPopupGrabRequiresGrabbingParent(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	topIface, err := b.NewWindow(&driver.WindowOptions{Title: "Top", Width: 600, Height: 400, Surface: true}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow top: %v", err)
	}
	top := topIface.(*window)
	roundtripOrFail(t, b)

	// Open a non-focusable (non-grabbing) popup P1.
	p1Iface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  top,
		Width:   220,
		Height:  160,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 20, Y: 20, Width: 40, Height: 20}, Focusable: false},
		Surface: true,
	}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow P1: %v", err)
	}
	p1 := p1Iface.(*window)
	roundtripOrFail(t, b)

	if p1.hasGrab {
		t.Fatal("non-focusable popup P1 unexpectedly recorded hasGrab=true")
	}

	// Even with a fresh press serial, a child popup under non-grabbing P1 MUST NOT call xdg_popup.grab.
	b.lastPressSerial = fc.nextSerial()

	p2Iface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  p1,
		Width:   160,
		Height:  120,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 10, Y: 10, Width: 20, Height: 20}, Focusable: true},
		Surface: true,
	}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow P2: %v", err)
	}
	p2 := p2Iface.(*window)
	roundtripOrFail(t, b)

	if p2.hasGrab {
		t.Fatal("focusable child P2 under non-grabbing parent P1 recorded hasGrab=true")
	}
	if grabs := countReqs(fc, wlxdg.PopupInterface.Name, "grab", p2.xdgPopup.ID()); len(grabs) != 0 {
		t.Fatalf("P2 issued %d xdg_popup.grab requests under non-grabbing parent, want 0", len(grabs))
	}

	// Close P2, then open a chrome popupMenu (and nested submenu) anchored to non-grabbing P1:
	// neither root menu nor submenu may issue xdg_popup.grab.
	p2.Close()
	roundtripOrFail(t, b)

	items := []*driver.MenuItem{
		{
			ID: 1, Type: driver.MenuItemSubmenu, Label: "More", Enabled: true, Visible: true,
			Submenu: &driver.Menu{
				Items: []*driver.MenuItem{
					{ID: 2, Type: driver.MenuItemNormal, Label: "Leaf", Enabled: true, Visible: true},
				},
			},
		},
	}
	pm := b.createPopupMenu(items, false, p1, nil, driver.Rect{X: 10, Y: 10, Width: 1, Height: 1})
	if pm == nil {
		t.Fatal("createPopupMenu returned nil")
	}
	roundtripOrFail(t, b)
	if pm.hasGrab {
		t.Fatal("chrome popupMenu under non-grabbing popup parent recorded hasGrab=true")
	}
	if grabs := countReqs(fc, wlxdg.PopupInterface.Name, "grab", pm.xdgPop.ID()); len(grabs) != 0 {
		t.Fatalf("chrome popupMenu issued %d xdg_popup.grab requests under non-grabbing parent, want 0", len(grabs))
	}

	pm.openSubmenu(0, false)
	roundtripOrFail(t, b)
	if pm.child == nil {
		t.Fatal("submenu did not open")
	}
	if pm.child.hasGrab {
		t.Fatal("chrome submenu under non-grabbing parent menu recorded hasGrab=true")
	}
	if grabs := countReqs(fc, wlxdg.PopupInterface.Name, "grab", pm.child.xdgPop.ID()); len(grabs) != 0 {
		t.Fatalf("chrome submenu issued %d xdg_popup.grab requests under non-grabbing parent, want 0", len(grabs))
	}

	pm.destroy()
	p1.Close()
	top.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Findings #3 & #4: Popup Hide -> Show recreates xdg_surface + xdg_popup; tray flyout keeps single toplevel ---

func TestWindowAuditPopupHideShowRecreatesXdgSurfaceAndPopup(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	topIface, err := b.NewWindow(&driver.WindowOptions{Title: "Top", Width: 600, Height: 400, Surface: true}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow top: %v", err)
	}
	top := topIface.(*window)
	roundtripOrFail(t, b)

	popH := &stateWindowHandler{shouldClose: false}
	popIface, err := b.NewWindow(&driver.WindowOptions{
		Parent:  top,
		Width:   200,
		Height:  150,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 30, Y: 30, Width: 40, Height: 20}},
		Surface: true,
	}, popH)
	if err != nil {
		t.Fatalf("NewWindow popup: %v", err)
	}
	pop := popIface.(*window)
	pop.Show()
	pix := make([]byte, 200*150*4)
	pop.PresentPixels(pix, 200*4, 200, 150)
	roundtripOrFail(t, b)

	origXdgID := pop.xdgSurface.ID()
	origPopID := pop.xdgPopup.ID()
	if origXdgID == 0 || origPopID == 0 {
		t.Fatalf("expected non-zero initial xdg_surface=%d and xdg_popup=%d", origXdgID, origPopID)
	}

	// Hide must destroy BOTH xdg_popup and xdg_surface (in reverse order) and unmap wl_surface.
	pop.Hide()
	roundtripOrFail(t, b)

	if !pop.xdgPopup.IsZero() || !pop.xdgSurface.IsZero() {
		t.Fatalf("after Hide(): xdgPopupZero=%v xdgSurfaceZero=%v, want both true", pop.xdgPopup.IsZero(), pop.xdgSurface.IsZero())
	}

	var popDestroyIdx, xdgDestroyIdx = -1, -1
	fc.mu.Lock()
	for i, r := range fc.reqs {
		if r.Iface == wlxdg.PopupInterface.Name && r.Name == "destroy" && r.ObjID == origPopID {
			popDestroyIdx = i
		}
		if r.Iface == wlxdg.SurfaceInterface.Name && r.Name == "destroy" && r.ObjID == origXdgID {
			xdgDestroyIdx = i
		}
	}
	fc.mu.Unlock()
	if popDestroyIdx < 0 || xdgDestroyIdx < 0 || popDestroyIdx >= xdgDestroyIdx {
		t.Fatalf("destroy order invalid: xdg_popup.destroy@%d, xdg_surface.destroy@%d", popDestroyIdx, xdgDestroyIdx)
	}

	// Show must construct a brand-new xdg_surface + xdg_popup pair and complete configure cleanly.
	pop.Show()
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	if !pop.IsVisible() || !pop.configured {
		t.Fatalf("after Show(): visible=%v configured=%v, want (true, true)", pop.IsVisible(), pop.configured)
	}
	newXdgID := pop.xdgSurface.ID()
	newPopID := pop.xdgPopup.ID()
	if newXdgID == 0 || newXdgID == origXdgID {
		t.Fatalf("remap reused old xdg_surface ID %d (new=%d)", origXdgID, newXdgID)
	}
	if newPopID == 0 || newPopID == origPopID {
		t.Fatalf("remap did not create fresh xdg_popup ID (old=%d, new=%d)", origPopID, newPopID)
	}
	if calls := countReqs(fc, wlxdg.SurfaceInterface.Name, "get_popup", origXdgID); len(calls) != 1 {
		t.Fatalf("orig xdg_surface#%d get_popup count = %d, want 1", origXdgID, len(calls))
	}

	// Presenting after remap must work without any protocol violations.
	pop.PresentPixels(pix, 200*4, 200, 150)
	roundtripOrFail(t, b)

	pop.Close()
	top.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

func TestWindowAuditTrayFlyoutRemapPreservesSingleToplevel(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	// Tray-anchored flyout (Flyout != nil, Parent == nil) falls back to xdg_toplevel.
	trayIface, err := b.NewWindow(&driver.WindowOptions{
		Title:   "TrayFlyout",
		Width:   240,
		Height:  300,
		Flyout:  &driver.Flyout{Anchor: driver.Rect{X: 0, Y: 0, Width: 24, Height: 24}, Focusable: true},
		Surface: true,
	}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow tray flyout: %v", err)
	}
	w := trayIface.(*window)
	roundtripOrFail(t, b)

	if w.role != roleToplevel || w.xdgToplevel.IsZero() || !w.xdgPopup.IsZero() {
		t.Fatalf("tray flyout role=%v toplevelZero=%v popupZero=%v", w.role, w.xdgToplevel.IsZero(), w.xdgPopup.IsZero())
	}
	origXdgID := w.xdgSurface.ID()
	origTopID := w.xdgToplevel.ID()

	w.Show()
	pix := make([]byte, 240*300*4)
	w.PresentPixels(pix, 240*4, 240, 300)
	roundtripOrFail(t, b)

	w.Hide()
	roundtripOrFail(t, b)

	w.Show()
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	if w.xdgToplevel.ID() != origTopID {
		t.Fatalf("tray flyout remap replaced xdg_toplevel %d with %d", origTopID, w.xdgToplevel.ID())
	}
	if calls := countReqs(fc, wlxdg.SurfaceInterface.Name, "get_toplevel", origXdgID); len(calls) != 1 {
		t.Fatalf("xdg_surface#%d get_toplevel count = %d, want 1", origXdgID, len(calls))
	}

	w.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Finding #6: Hidden windows never attach/commit a non-null buffer before Show ---

func TestWindowAuditHiddenWindowNeverMapsBeforeShow(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wh := &stateWindowHandler{shouldClose: true}
	wIface, err := b.NewWindow(&driver.WindowOptions{
		Title:   "HiddenWindow",
		Width:   320,
		Height:  240,
		Surface: true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	surfID := w.surface.ID()
	roundtripOrFail(t, b)

	if !w.configured || w.visible {
		t.Fatalf("initial state: configured=%v visible=%v, want (true, false)", w.configured, w.visible)
	}

	// RequestFrame while hidden must NOT arm immediate timers or wl_surface.frame callbacks.
	w.RequestFrame(driver.FrameImmediate)
	w.RequestFrame(driver.FramePaced)
	w.WillPresent()
	roundtripOrFail(t, b)

	if w.frameImmediate || !w.frameCallback.IsZero() {
		t.Fatalf("hidden window armed frame pacing: immediate=%v cbZero=%v", w.frameImmediate, w.frameCallback.IsZero())
	}

	// Direct PresentPixels while hidden must queue in pendingShm and NEVER attach a non-null buffer.
	pix := make([]byte, 320*240*4)
	w.PresentPixels(pix, 320*4, 320, 240)
	w.FirstFrame()
	roundtripOrFail(t, b)

	if !w.hasPendingShm || w.firstFrameDone {
		t.Fatalf("hidden PresentPixels state: hasPendingShm=%v firstFrameDone=%v, want (true, false)", w.hasPendingShm, w.firstFrameDone)
	}
	for _, r := range countReqs(fc, core.SurfaceInterface.Name, "attach", surfID) {
		if bufID := r.Args[0].(uint32); bufID != 0 {
			t.Fatalf("hidden window attached non-null buffer %d before Show()", bufID)
		}
	}

	// Calling Show() must flush the retained frame and map the surface cleanly.
	w.Show()
	roundtripOrFail(t, b)

	if !w.IsVisible() || w.hasPendingShm || !w.firstFrameDone {
		t.Fatalf("after Show(): visible=%v hasPendingShm=%v firstFrameDone=%v, want (true, false, true)",
			w.IsVisible(), w.hasPendingShm, w.firstFrameDone)
	}
	var nonNullAttaches int
	for _, r := range countReqs(fc, core.SurfaceInterface.Name, "attach", surfID) {
		if bufID := r.Args[0].(uint32); bufID != 0 {
			nonNullAttaches++
		}
	}
	if nonNullAttaches == 0 {
		t.Fatal("Show() did not flush pending SHM buffer onto wl_surface")
	}

	w.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Finding #11: Role creation errors propagate from NewWindow and unwind partial resources ---

type failingMarshalTransport struct {
	coreBenchTransport
	failIface string
	failReq   string
	destroyed []string
}

func (t *failingMarshalTransport) Marshal(obj wlx.Object, opcode uint16, newIface *wlx.InterfaceDesc, newVersion uint32, args []wlx.Arg) (wlx.Object, error) {
	iface := obj.Interface()
	if iface != nil && int(opcode) < len(iface.Requests) {
		req := &iface.Requests[opcode]
		if iface.Name == t.failIface && req.Name == t.failReq {
			return wlx.Object{}, errors.New("injected protocol constructor error")
		}
		if req.IsDestructor {
			t.destroyed = append(t.destroyed, iface.Name)
		}
	}
	t.wireOps++
	var created wlx.Object
	if newIface != nil {
		t.nextID++
		created = wlx.NewObject(t, newIface, t.nextID, newVersion, 0, uint64(t.nextID))
	}
	return created, nil
}

func TestWindowAuditRoleCreationFailurePropagatesAndUnwinds(t *testing.T) {
	cases := []struct {
		name      string
		failIface string
		failReq   string
		makeOpts  func(parent *window) *driver.WindowOptions
		wantXdg   bool
	}{
		{
			name:      "GetToplevelFails",
			failIface: wlxdg.SurfaceInterface.Name,
			failReq:   "get_toplevel",
			makeOpts: func(*window) *driver.WindowOptions {
				return &driver.WindowOptions{Title: "FailTop", Width: 200, Height: 100}
			},
			wantXdg: true,
		},
		{
			name:      "GetLayerSurfaceFails",
			failIface: wlr.LayerShellV1Interface.Name,
			failReq:   "get_layer_surface",
			makeOpts: func(*window) *driver.WindowOptions {
				return &driver.WindowOptions{Panel: true, Width: 200, Height: 100}
			},
		},
		{
			name:      "CreatePositionerFails",
			failIface: wlxdg.WmBaseInterface.Name,
			failReq:   "create_positioner",
			makeOpts: func(p *window) *driver.WindowOptions {
				return &driver.WindowOptions{Parent: p, Width: 150, Height: 100, Flyout: &driver.Flyout{}}
			},
			wantXdg: true,
		},
		{
			name:      "GetPopupFails",
			failIface: wlxdg.SurfaceInterface.Name,
			failReq:   "get_popup",
			makeOpts: func(p *window) *driver.WindowOptions {
				return &driver.WindowOptions{Parent: p, Width: 150, Height: 100, Flyout: &driver.Flyout{}}
			},
			wantXdg: true,
		},
		{
			name:      "LayerGetPopupFails",
			failIface: wlr.LayerSurfaceV1Interface.Name,
			failReq:   "get_popup",
			makeOpts: func(p *window) *driver.WindowOptions {
				return &driver.WindowOptions{Parent: p, Width: 150, Height: 100, Flyout: &driver.Flyout{}}
			},
			wantXdg: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &failingMarshalTransport{
				coreBenchTransport: *newCoreBenchTransport(),
			}
			b := New().(*Backend)
			b.conn = tr
			b.wl = &wlglobals.Globals{
				Compositor:         core.CompositorFromObject(wlx.NewObject(tr, &core.CompositorInterface, 2, 6, 0, 2)),
				Shm:                core.ShmFromObject(wlx.NewObject(tr, &core.ShmInterface, 3, 1, 0, 3)),
				Viewporter:         wp.ViewporterFromObject(wlx.NewObject(tr, &wp.ViewporterInterface, 4, 1, 0, 4)),
				FractionalScaleMgr: wp.FractionalScaleManagerV1FromObject(wlx.NewObject(tr, &wp.FractionalScaleManagerV1Interface, 5, 1, 0, 5)),
				XdgWmBase:          wlxdg.WmBaseFromObject(wlx.NewObject(tr, &wlxdg.WmBaseInterface, 6, 6, 0, 6)),
				LayerShell:         wlr.LayerShellV1FromObject(wlx.NewObject(tr, &wlr.LayerShellV1Interface, 7, 4, 0, 7)),
			}

			var parent *window
			if tc.name == "LayerGetPopupFails" {
				pIface, err := b.NewWindow(&driver.WindowOptions{Panel: true, Width: 300, Height: 200}, &stateWindowHandler{})
				if err != nil {
					t.Fatalf("create layer parent: %v", err)
				}
				parent = pIface.(*window)
			} else if tc.name == "CreatePositionerFails" || tc.name == "GetPopupFails" {
				pIface, err := b.NewWindow(&driver.WindowOptions{Title: "Parent", Width: 300, Height: 200}, &stateWindowHandler{})
				if err != nil {
					t.Fatalf("create toplevel parent: %v", err)
				}
				parent = pIface.(*window)
			}
			baseWinCount := len(b.windows)
			tr.destroyed = nil
			tr.failIface = tc.failIface
			tr.failReq = tc.failReq

			wh := &stateWindowHandler{shouldClose: true}
			win, err := b.NewWindow(tc.makeOpts(parent), wh)
			if err == nil || win != nil {
				t.Fatalf("NewWindow = (%v, %v), want (nil, non-nil error)", win, err)
			}
			if len(b.windows) != baseWinCount {
				t.Fatalf("b.windows leaked failed window: got %d, want %d", len(b.windows), baseWinCount)
			}
			if wh.closed {
				t.Fatal("failed NewWindow emitted spurious Closed() callback")
			}
			if !slices.Contains(tr.destroyed, core.SurfaceInterface.Name) {
				t.Fatalf("failed NewWindow did not destroy wl_surface; destroyed=%v", tr.destroyed)
			}
			if tc.wantXdg && !slices.Contains(tr.destroyed, wlxdg.SurfaceInterface.Name) {
				t.Fatalf("failed NewWindow did not destroy xdg_surface; destroyed=%v", tr.destroyed)
			}
		})
	}
}

// --- Finding #18: Fractional scale disabled without usable viewport & clamped on wl_surface < v3 ---

func TestWindowAuditScalingWithoutViewportAndOldSurfaceVersion(t *testing.T) {
	t.Run("NoViewportUsesConsistentIntegerScale", func(t *testing.T) {
		fc := startFakeCompositor(t)
		b := withFakeBackend(t, fc, nil)
		// Simulate compositor advertising fractional_scale without wp_viewporter.
		b.wl.Viewporter = wp.Viewporter{}

		wIface, err := b.NewWindow(&driver.WindowOptions{Title: "NoVP", Width: 102, Height: 80, Surface: true}, &stateWindowHandler{shouldClose: true})
		if err != nil {
			t.Fatalf("NewWindow: %v", err)
		}
		w := wIface.(*window)
		roundtripOrFail(t, b)

		if !w.viewport.IsZero() || !w.fractionalScale.IsZero() {
			t.Fatalf("without viewporter: vpZero=%v fsZero=%v, want both true", w.viewport.IsZero(), w.fractionalScale.IsZero())
		}
		fc.mu.Lock()
		fsID := fc.fracScaleBySurf[w.surface.ID()]
		fc.mu.Unlock()
		if fsID != 0 {
			t.Fatalf("window requested wp_fractional_scale_v1 (%d) despite missing wp_viewport", fsID)
		}

		w.updateScale(1.5)
		roundtripOrFail(t, b)
		if _, _, sc := w.Size(); sc != 2.0 {
			t.Fatalf("scale without viewport after 1.5 = %v, want integer 2.0", sc)
		}
		bsReqs := countReqs(fc, core.SurfaceInterface.Name, "set_buffer_scale", w.surface.ID())
		if len(bsReqs) == 0 || bsReqs[len(bsReqs)-1].Args[0].(int32) != 2 {
			t.Fatalf("expected wl_surface.set_buffer_scale(2), got %+v", bsReqs)
		}

		// Chrome layer without viewport must also clamp scale to integer so canvas pixels match buffer_scale.
		var cl chromeLayer
		cl.surface = w.surface
		c := cl.acquireCanvas(102, 40, 1.5, true)
		if c.scale != 2.0 || c.pw != 204 || c.ph != 80 {
			t.Fatalf("chrome canvas without viewport: scale=%v size=%dx%d, want (2, 204x80)", c.scale, c.pw, c.ph)
		}

		w.Close()
		roundtripOrFail(t, b)
		fc.assertNoViolations(t)
	})

	t.Run("SurfaceV2ClampsScaleToOne", func(t *testing.T) {
		tr := newCoreBenchTransport()
		b := New().(*Backend)
		b.conn = tr
		b.wl = &wlglobals.Globals{
			Compositor: core.CompositorFromObject(wlx.NewObject(tr, &core.CompositorInterface, 2, 2, 0, 2)),
		}
		surfV2 := core.SurfaceFromObject(wlx.NewObject(tr, &core.SurfaceInterface, 20, 2, 0, 20))
		w := &window{
			b:          b,
			surface:    surfV2,
			width:      300,
			height:     200,
			scale:      1.0,
			configured: true,
			visible:    true,
			outputs:    map[uint32]bool{},
		}
		opsBefore := tr.wireOps
		w.updateScale(2.0)
		if _, _, sc := w.Size(); sc != 1.0 {
			t.Fatalf("wl_surface v2 scale = %v, want 1.0", sc)
		}
		if tr.wireOps != opsBefore {
			t.Fatalf("wl_surface v2 emitted %d wire ops on scale change, want 0", tr.wireOps-opsBefore)
		}
		if sc := chromeScaleFor(b, w); sc != 1.0 {
			t.Fatalf("chromeScaleFor(compositor v2) = %v, want 1.0", sc)
		}
		var cl chromeLayer
		cl.surface = surfV2
		c := cl.acquireCanvas(100, 30, 2.0, true)
		if c.scale != 1.0 || c.pw != 100 || c.ph != 30 {
			t.Fatalf("chrome canvas on wl_surface v2: scale=%v size=%dx%d, want (1, 100x30)", c.scale, c.pw, c.ph)
		}
	})
}

// --- Finding #19: Configure axes resolved independently + constrained popup menu width honored ---

func TestWindowAuditConfigureAxesIndependentAndPopupConstrainedWidth(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	// 1. Toplevel configure with (800, 0) then (0, 600).
	topIface, err := b.NewWindow(&driver.WindowOptions{Title: "AxesTop", Width: 400, Height: 300, Surface: true}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow top: %v", err)
	}
	top := topIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	xs := fc.surfXdg[top.surface.ID()]
	fc.mu.Unlock()

	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(800), int32(0), []uint32{wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	if gw, gh, _ := top.Size(); gw != 800 || gh != 300 {
		t.Fatalf("toplevel configure(800, 0) -> %.0fx%.0f, want 800x300", gw, gh)
	}

	_ = fc.sendEvent(xs.toplevelID, &wlxdg.ToplevelInterface, "configure", int32(0), int32(600), []uint32{wlxdg.ToplevelStateActivated})
	_ = fc.sendEvent(xs.xdgSurfID, &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)
	if gw, gh, _ := top.Size(); gw != 800 || gh != 600 {
		t.Fatalf("toplevel configure(0, 600) -> %.0fx%.0f, want 800x600", gw, gh)
	}

	// 2. Layer-shell configure with (500, 0) then (0, 250).
	panelIface, err := b.NewWindow(&driver.WindowOptions{Panel: true, Width: 320, Height: 200, Surface: true}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow panel: %v", err)
	}
	panel := panelIface.(*window)
	roundtripOrFail(t, b)

	fc.mu.Lock()
	lsID := fc.surfLayer[panel.surface.ID()]
	fc.mu.Unlock()
	_ = fc.sendEvent(lsID, &wlr.LayerSurfaceV1Interface, "configure", fc.nextSerial(), uint32(500), uint32(0))
	roundtripOrFail(t, b)
	if gw, gh, _ := panel.Size(); gw != 500 || gh != 200 {
		t.Fatalf("layer configure(500, 0) -> %.0fx%.0f, want 500x200", gw, gh)
	}
	_ = fc.sendEvent(lsID, &wlr.LayerSurfaceV1Interface, "configure", fc.nextSerial(), uint32(0), uint32(250))
	roundtripOrFail(t, b)
	if gw, gh, _ := panel.Size(); gw != 500 || gh != 250 {
		t.Fatalf("layer configure(0, 250) -> %.0fx%.0f, want 500x250", gw, gh)
	}

	// 3. Chrome popupMenu constrained narrower than its desired width.
	items := []*driver.MenuItem{
		{ID: 1, Type: driver.MenuItemNormal, Label: "A Very Long Menu Item Label That Exceeds Narrow Constraints", Accelerator: "Ctrl+Shift+P", Enabled: true, Visible: true},
		{ID: 2, Type: driver.MenuItemSeparator, Visible: true},
		{ID: 3, Type: driver.MenuItemSubmenu, Label: "Nested Submenu Entry", Enabled: true, Visible: true, Submenu: &driver.Menu{Items: []*driver.MenuItem{{ID: 4, Label: "X", Enabled: true, Visible: true}}}},
	}
	pm := b.createPopupMenu(items, false, top, nil, driver.Rect{X: 10, Y: 10, Width: 1, Height: 1})
	if pm == nil {
		t.Fatal("createPopupMenu returned nil")
	}
	roundtripOrFail(t, b)

	origW := pm.width
	if origW <= 120 {
		t.Fatalf("expected wide natural popup width > 120, got %d", origW)
	}
	_ = fc.sendEvent(pm.xdgPop.ID(), &wlxdg.PopupInterface, "configure", int32(0), int32(0), int32(96), int32(80))
	_ = fc.sendEvent(pm.layer.xdgSurf.ID(), &wlxdg.SurfaceInterface, "configure", fc.nextSerial())
	roundtripOrFail(t, b)

	if pm.width != 96 || pm.height != 80 {
		t.Fatalf("constrained popupMenu size = %dx%d, want 96x80", pm.width, pm.height)
	}
	if pm.layer.canvas == nil || pm.layer.canvas.w != 96 || pm.layer.canvas.h != 80 {
		t.Fatalf("constrained popupMenu canvas = %+v, want 96x80", pm.layer.canvas)
	}

	pm.destroy()
	panel.Close()
	top.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Finding #21 & #22: Chrome destroy clears touch routing + Touch move/resize passes touch serial ---

func TestWindowAuditChromeDestroyClearsTouchAndTouchSerialMoveResize(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)
	// Force fallback CSD titlebar (as on GNOME/Mutter without decoration manager).
	b.wl.DecorationMgr = wlxdg.DecorationManagerV1{}

	wIface, err := b.NewWindow(&driver.WindowOptions{
		Title:     "CSDTouch",
		Width:     480,
		Height:    320,
		Resizable: true,
		Movable:   true,
		Surface:   true,
	}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow CSD: %v", err)
	}
	w := wIface.(*window)
	w.Show()
	roundtripOrFail(t, b)

	if w.csdBar == nil || w.csdBar.layer.surface.IsZero() {
		t.Fatal("expected fallback csdTitleBar to be created and visible")
	}

	// Finding #22: set a stale mouse serial, then touch-down on CSD titlebar center and resize corner.
	b.lastButtonSerial = 111
	fc.mu.Lock()
	touchID := fc.touchID
	fc.mu.Unlock()
	if touchID == 0 {
		t.Fatal("Backend did not bind wl_touch")
	}

	const touchMoveSerial uint32 = 777
	_ = fc.sendEvent(touchID, &core.TouchInterface, "down", touchMoveSerial, uint32(10), w.csdBar.layer.surface.ID(), int32(1), 240.0, 18.0)
	_ = fc.sendEvent(touchID, &core.TouchInterface, "frame")
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	moveReqs := countReqs(fc, wlxdg.ToplevelInterface.Name, "move", w.xdgToplevel.ID())
	if len(moveReqs) != 1 || moveReqs[0].Args[1].(uint32) != touchMoveSerial {
		t.Fatalf("touch CSD move requests = %+v, want 1 move with serial %d", moveReqs, touchMoveSerial)
	}
	_ = fc.sendEvent(touchID, &core.TouchInterface, "up", fc.nextSerial(), uint32(12), int32(1))
	_ = fc.sendEvent(touchID, &core.TouchInterface, "frame")
	roundtripOrFail(t, b)

	const touchResizeSerial uint32 = 888
	_ = fc.sendEvent(touchID, &core.TouchInterface, "down", touchResizeSerial, uint32(20), w.csdBar.layer.surface.ID(), int32(2), 1.0, 1.0)
	_ = fc.sendEvent(touchID, &core.TouchInterface, "frame")
	roundtripOrFail(t, b)
	roundtripOrFail(t, b)

	resizeReqs := countReqs(fc, wlxdg.ToplevelInterface.Name, "resize", w.xdgToplevel.ID())
	if len(resizeReqs) != 1 || resizeReqs[0].Args[1].(uint32) != touchResizeSerial {
		t.Fatalf("touch CSD resize requests = %+v, want 1 resize with serial %d", resizeReqs, touchResizeSerial)
	}

	// Finding #21: while slot 2 touch is STILL active on w.csdBar, destroy w.csdBar and verify touch state clears.
	if !b.hasChromeTouch || b.chromeTouchSurf != w.csdBar {
		t.Fatalf("expected active chrome touch on csdBar, got has=%v surf=%v", b.hasChromeTouch, b.chromeTouchSurf)
	}
	bar := w.csdBar
	w.csdBar = nil
	bar.destroy()

	if b.hasChromeTouch || b.chromeTouchSurf != nil || b.chromeTouchSlot != 0 {
		t.Fatalf("chromeLayer.destroy left stale touch routing: has=%v surf=%v slot=%d",
			b.hasChromeTouch, b.chromeTouchSurf, b.chromeTouchSlot)
	}

	// Subsequent motion/up for the orphaned touch slot must be ignored safely.
	_ = fc.sendEvent(touchID, &core.TouchInterface, "motion", uint32(25), int32(2), 30.0, 10.0)
	_ = fc.sendEvent(touchID, &core.TouchInterface, "up", fc.nextSerial(), uint32(30), int32(2))
	_ = fc.sendEvent(touchID, &core.TouchInterface, "frame")
	roundtripOrFail(t, b)

	w.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Findings #27 & #7: SetTextInput client switch cancels marked text & bumps generation; SetDropFormats ---

type auditTextClient struct {
	marked     string
	hasMark    bool
	unmarkCnt  int
	clearCalls int
}

func (c *auditTextClient) Selection() driver.TextSelection { return driver.TextSelection{} }
func (c *auditTextClient) MarkedRange() (driver.TextRange, bool) {
	if !c.hasMark {
		return driver.TextRange{}, false
	}
	return driver.TextRange{Start: 0, End: len(c.marked)}, true
}
func (c *auditTextClient) TextForRange(driver.TextRange) (string, driver.TextRange) {
	return c.marked, driver.TextRange{Start: 0, End: len(c.marked)}
}
func (c *auditTextClient) ReplaceText(_ *driver.TextRange, text string) {
	c.marked = text
	c.hasMark = false
}
func (c *auditTextClient) SetMarkedText(_ *driver.TextRange, text string, _ driver.TextRange) {
	c.marked = text
	c.hasMark = text != ""
	if text == "" {
		c.clearCalls++
	}
}
func (c *auditTextClient) UnmarkText() {
	c.hasMark = false
	c.unmarkCnt++
}
func (c *auditTextClient) BoundsForRange(driver.TextRange) (geom.RectF, driver.TextRange, bool) {
	return geom.RectF{}, driver.TextRange{}, false
}
func (c *auditTextClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

func TestWindowAuditSetTextInputSwitchAndSetDropFormats(t *testing.T) {
	fc := startFakeCompositor(t)
	b := withFakeBackend(t, fc, nil)

	wIface, err := b.NewWindow(&driver.WindowOptions{Title: "IMEAndDrop", Width: 400, Height: 300, Surface: true}, &stateWindowHandler{shouldClose: true})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	roundtripOrFail(t, b)

	clientA := &auditTextClient{marked: "nihao", hasMark: true}
	clientB := &auditTextClient{}

	w.SetTextInput(driver.TextInputState{Active: true, Client: clientA})
	gen1 := w.textInputGen
	if gen1 == 0 {
		t.Fatal("expected textInputGen to increment on activation")
	}
	b.textInputFocus = w
	b.imeComposing = true

	// Switching from clientA to clientB must cancel marked text on clientA, bump textInputGen, and clear imeComposing.
	w.SetTextInput(driver.TextInputState{Active: true, Client: clientB})
	if clientA.hasMark || clientA.clearCalls != 1 || clientA.unmarkCnt != 1 {
		t.Fatalf("previous clientA marked text not cancelled on switch: hasMark=%v clearCalls=%d unmarkCnt=%d",
			clientA.hasMark, clientA.clearCalls, clientA.unmarkCnt)
	}
	if w.textInputGen <= gen1 {
		t.Fatalf("textInputGen did not advance on client switch: before=%d after=%d", gen1, w.textInputGen)
	}
	if b.imeComposing {
		t.Fatal("imeComposing remained true after switching text client")
	}

	// SetDropFormats must store an isolated copy and clear on empty slice.
	in := []transfer.Format{transfer.Text, transfer.FileList}
	w.SetDropFormats(in)
	in[0] = transfer.HTML
	if !slices.Equal(w.dropFormats, []transfer.Format{transfer.Text, transfer.FileList}) {
		t.Fatalf("SetDropFormats stored %v, want [text filelist]", w.dropFormats)
	}
	w.SetDropFormats(nil)
	if w.dropFormats != nil {
		t.Fatalf("SetDropFormats(nil) left %v", w.dropFormats)
	}

	w.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}

// --- Finding #55: Window controls created and updated when portal button-layout arrives after startup ---

func startAuditPrivateBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not in PATH")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "bus")
	cfgPath := filepath.Join(dir, "session.conf")
	cfg := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`, sock)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write dbus config: %v", err)
	}
	cmd := exec.Command(bin, "--config-file="+cfgPath, "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("dbus-daemon stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dbus-daemon: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		addrCh <- strings.TrimSpace(line)
	}()
	select {
	case addr := <-addrCh:
		return addr
	case err := <-errCh:
		t.Fatalf("read dbus-daemon address: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dbus-daemon address")
	}
	return ""
}

type titleBarSpyHandler struct {
	stateWindowHandler
	tbMu      sync.Mutex
	tbChanges int
}

func (h *titleBarSpyHandler) TitleBarChanged() {
	h.tbMu.Lock()
	h.tbChanges++
	h.tbMu.Unlock()
}

func (h *titleBarSpyHandler) titleBarChanges() int {
	h.tbMu.Lock()
	defer h.tbMu.Unlock()
	return h.tbChanges
}

func TestWindowAuditTitleBarControlsCreatedWhenPortalLayoutArrivesLate(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("XDG_SESSION_DESKTOP", "gnome")

	busAddr := startAuditPrivateBus(t)
	portalConn, err := dbus.Dial(busAddr)
	if err != nil {
		t.Fatalf("dbus.Dial: %v", err)
	}
	t.Cleanup(func() { _ = portalConn.Close() })
	if err := portalConn.Auth(nil); err != nil {
		t.Fatalf("dbus Auth: %v", err)
	}
	if err := portalConn.Hello(); err != nil {
		t.Fatalf("dbus Hello: %v", err)
	}

	readAllEntered := make(chan struct{}, 1)
	readAllRelease := make(chan struct{})
	if err := portalConn.ExportMethodTable(map[string]any{
		"ReadAll": func([]string) (map[string]map[string]dbus.Variant, *dbus.Error) {
			select {
			case readAllEntered <- struct{}{}:
			default:
			}
			<-readAllRelease
			return map[string]map[string]dbus.Variant{
				xdg.AppearanceSettingsNS: {"color-scheme": dbus.MakeVariant(uint32(1))},
				xdg.GnomeWMSettingsNS:    {"button-layout": dbus.MakeVariant(":minimize,maximize,close")},
			}, nil
		},
	}, xdg.PortalPath, xdg.SettingsPortalIface); err != nil {
		t.Fatalf("ExportMethodTable: %v", err)
	}
	reply, err := portalConn.RequestName(xdg.PortalDest, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = (%v, %v)", xdg.PortalDest, reply, err)
	}

	fc := startFakeCompositor(t)
	// Point Backend at our isolated fake portal D-Bus after startFakeCompositor cleared it.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", busAddr)
	b := withFakeBackend(t, fc, nil)

	select {
	case <-readAllEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for portal Settings.ReadAll warmup")
	}

	wh := &titleBarSpyHandler{stateWindowHandler: stateWindowHandler{shouldClose: true}}
	wIface, err := b.NewWindow(&driver.WindowOptions{
		Title:         "LateButtons",
		Width:         600,
		Height:        400,
		TitleBarStyle: "hidden",
		Surface:       true,
	}, wh)
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	w := wIface.(*window)
	w.Show()
	roundtripOrFail(t, b)

	// During portal warmup, button-layout is empty so w.controls starts nil.
	if w.controls != nil {
		t.Fatalf("expected w.controls == nil during portal warmup, got %+v", w.controls)
	}
	w.SetWindowButtonsTheme("dark")

	// Release portal warmup and step main loop so onPortalSettingChanged runs.
	close(readAllRelease)
	deadline := time.Now().Add(3 * time.Second)
	for w.controls == nil && time.Now().Before(deadline) {
		if err := b.stepLoop(); err != nil {
			t.Fatalf("stepLoop: %v", err)
		}
	}
	roundtripOrFail(t, b)

	if w.controls == nil {
		t.Fatal("w.controls remained nil after portal button-layout arrived")
	}
	if !slices.Equal(w.controls.buttons, []string{winBtnMinimize, winBtnMaximize, winBtnClose}) {
		t.Fatalf("w.controls.buttons = %v, want [minimize maximize close]", w.controls.buttons)
	}
	if w.controls.themeSource != "dark" {
		t.Fatalf("w.controls.themeSource = %q, want dark (preserved across late init)", w.controls.themeSource)
	}
	if tb := w.TitleBar(); tb.Right <= 0 || tb.Height <= 0 {
		t.Fatalf("w.TitleBar() = %+v, want positive Right and Height", tb)
	}
	if wh.titleBarChanges() < 1 {
		t.Fatalf("TitleBarChanged count = %d, want >= 1", wh.titleBarChanges())
	}

	// Clearing button-layout via live SettingChanged must destroy w.controls and notify TitleBarChanged.
	prevChanges := wh.titleBarChanges()
	if err := portalConn.Emit(xdg.PortalPath, xdg.SettingsPortalIface+".SettingChanged",
		xdg.GnomeWMSettingsNS, "button-layout", dbus.MakeVariant(":")); err != nil {
		t.Fatalf("Emit SettingChanged: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for w.controls != nil && time.Now().Before(deadline) {
		if err := b.stepLoop(); err != nil {
			t.Fatalf("stepLoop after clear: %v", err)
		}
	}
	roundtripOrFail(t, b)

	if w.controls != nil {
		t.Fatal("w.controls was not destroyed when portal button-layout became empty")
	}
	if tb := w.TitleBar(); tb != (driver.TitleBar{}) {
		t.Fatalf("w.TitleBar() after empty layout = %+v, want zero", tb)
	}
	if wh.titleBarChanges() <= prevChanges {
		t.Fatalf("TitleBarChanged did not fire when controls were removed: before=%d after=%d", prevChanges, wh.titleBarChanges())
	}

	w.Close()
	roundtripOrFail(t, b)
	fc.assertNoViolations(t)
}
