//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"slices"

	"github.com/ekesti/wlx"
	wldata "github.com/ekesti/wlx/data"
	"github.com/ekesti/wlx/proto/core"
	wlshm "github.com/ekesti/wlx/shm"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type activeDrag struct {
	win        *window
	req        driver.DragRequest
	source     *wldata.DragSource
	icon       core.Surface
	iconShm    *wlshm.Ring
	action     transfer.Operation
	buttonMask uint8
	done       func(transfer.Result)
}

func (c *wlClipboard) dndTarget() *window {
	w := c.dndWindow
	if w == nil || w.h == nil || w.closed || (c.b != nil && c.b.modalBlocksWindow(w)) {
		return nil
	}
	return w
}

func (c *wlClipboard) clearDnDState() {
	c.dndOffer = nil
	c.dndWindow = nil
	c.dndIsFile = false
	c.dndMIME = ""
	c.dndOp = transfer.None
	c.dndSentOffer = false
	c.dndHasURIList = false
	c.dndFormats = nil
	c.dndFirstMIME = ""
	c.dndFallbackMIME = ""
	c.dndDragEv = driver.DataDragEvent{}
}

func (c *wlClipboard) onDnDEnter(serial uint32, surf core.Surface, x, y float64, offer *wldata.Offer) {
	c.clearDnDState()
	c.dndSerial = serial
	c.dndWindow = c.b.windows[surf.ID()]
	c.dndX = x
	c.dndY = y
	c.dndOffer = offer
	if offer != nil {
		// Wayland advertises all offer MIMEs before wl_data_device.enter; parse
		// them once per drag enter instead of reallocating on every motion event.
		mimes := offer.MIMEs()
		c.dndHasURIList = offer.HasMIME(mimeURIList)
		c.dndFormats, c.dndFirstMIME = parseOfferMIMEs(mimes, c.drag != nil)
		if c.drag != nil {
			c.dndFormats = c.drag.req.Data.Formats()
		}
		if len(mimes) > 0 {
			c.dndFallbackMIME = mimes[0]
		}
	}
	c.acceptDnDOffer(true)
}

func (c *wlClipboard) onDnDMotion(_ uint32, x, y float64) {
	c.dndX = x
	c.dndY = y
	c.acceptDnDOffer(false)
}

func (c *wlClipboard) onDnDLeave() {
	if c.dndWindow != nil && c.dndOffer != nil {
		kind := driver.DataDragLeave
		if c.dndIsFile {
			kind = driver.FileDragLeave
		}
		c.dndWindow.send(driver.SurfaceEvent{Kind: kind})
	}
	c.clearDnDState()
}

func (c *wlClipboard) deliverDataDrop(w *window, data transfer.Data, fmts []transfer.Format, session string, op transfer.Operation) bool {
	ev := &driver.DataDragEvent{
		Offer:     transfer.Offer{Formats: fmts, Operations: op},
		Data:      data,
		Formats:   fmts,
		Session:   session,
		Operation: op,
	}
	return w.send(driver.SurfaceEvent{
		Kind: driver.DataDrop,
		X:    c.dndX,
		Y:    c.dndY,
		Drag: ev,
	}) == driver.OutcomeHandled && ev.Operation != transfer.None
}

func readOfferData(offer *wldata.Offer) (transfer.Data, []transfer.Format, bool) {
	var reps []transfer.Representation
	var fmts []transfer.Format
	for _, m := range offer.MIMEs() {
		if m == string(driver.DragSessionFormat) {
			continue
		}
		f, ok := formatForMIME(m)
		if !ok || slices.Contains(fmts, f) {
			continue
		}
		raw, err := offer.Read(m, 0)
		if err != nil {
			continue
		}
		reps = append(reps, transfer.Bytes(f, raw))
		fmts = append(fmts, f)
		if f == transfer.URIList && !slices.Contains(fmts, transfer.FileList) {
			reps = append(reps, transfer.Bytes(transfer.FileList, raw))
			fmts = append(fmts, transfer.FileList)
		}
	}
	if len(reps) == 0 {
		return transfer.Data{}, nil, false
	}
	return transfer.New(transfer.NewItem(reps...)), fmts, true
}

func (c *wlClipboard) onDnDDrop(offer *wldata.Offer) {
	if offer == nil {
		offer = c.dndOffer
	}
	if offer != nil {
		defer offer.Destroy()
	}
	defer c.clearDnDState()

	w := c.dndTarget()
	if offer == nil || w == nil {
		return
	}
	op := c.dndOp
	if op == transfer.None {
		op = transfer.Copy
	}
	accepted := false
	switch {
	case c.drag != nil:
		// Self-drop from our own process: deliver local transfer.Data directly
		// to preserve item boundaries and avoid deadlocking on pipe read.
		accepted = c.deliverDataDrop(w, c.drag.req.Data, c.drag.req.Data.Formats(), c.drag.req.Session, op)
	case c.dndIsFile:
		if raw, err := offer.Read(mimeURIList, 0); err == nil {
			if files := parseURIList(string(raw)); len(files) > 0 {
				accepted = w.send(driver.SurfaceEvent{
					Kind:  driver.FileDrop,
					X:     c.dndX,
					Y:     c.dndY,
					Files: files,
				}) == driver.OutcomeHandled
			}
		}
	case c.dndMIME != "":
		// Read all offered supported MIMEs so multi-format external drops
		// (e.g. text/html + text/plain) preserve every representation.
		if data, fmts, ok := readOfferData(offer); ok {
			accepted = c.deliverDataDrop(w, data, fmts, "", op)
		}
	}
	if accepted && c.dndMIME != "" {
		offer.Finish()
		c.b.flush()
	}
}

func defaultDnDOperation(ops transfer.Operation) transfer.Operation {
	switch {
	case ops&transfer.Copy != 0:
		return transfer.Copy
	case ops&transfer.Move != 0:
		return transfer.Move
	default:
		return ops & -ops
	}
}

func (c *wlClipboard) negotiateDnDTarget(w *window) (mime string, op transfer.Operation, isFile bool) {
	if c.drag == nil && c.dndHasURIList && w.send(driver.SurfaceEvent{
		Kind: driver.FileDragOver,
		X:    c.dndX,
		Y:    c.dndY,
	}) == driver.OutcomeHandled {
		return mimeURIList, transfer.Copy, true
	}

	if len(c.dndFormats) == 0 {
		return "", transfer.None, false
	}
	ops := transfer.Copy | transfer.Move
	if c.drag != nil {
		if allowed := c.drag.req.Operations.Allowed(); allowed != 0 {
			ops = allowed
		}
	}
	defaultOp := defaultDnDOperation(ops)
	c.dndDragEv = driver.DataDragEvent{
		Offer:     transfer.Offer{Formats: c.dndFormats, Operations: ops},
		Formats:   c.dndFormats,
		HasFiles:  c.dndHasURIList,
		Operation: defaultOp,
	}
	if c.drag != nil {
		c.dndDragEv.Data = c.drag.req.Data
		c.dndDragEv.Session = c.drag.req.Session
	}
	if w.send(driver.SurfaceEvent{
		Kind: driver.DataDragOver,
		X:    c.dndX,
		Y:    c.dndY,
		Drag: &c.dndDragEv,
	}) != driver.OutcomeHandled {
		return "", transfer.None, false
	}
	acceptedMIME := c.dndFirstMIME
	if acceptedMIME == "" {
		acceptedMIME = c.dndFallbackMIME
	}
	chosenOp := c.dndDragEv.Operation
	if chosenOp == transfer.None {
		chosenOp = defaultOp
	}
	return acceptedMIME, chosenOp, false
}

func (c *wlClipboard) acceptDnDOffer(forceWire bool) {
	if c.dndOffer == nil || c.dndWindow == nil || c.dndWindow.h == nil || c.dndWindow.closed {
		return
	}
	var acceptedMIME string
	var chosenOp transfer.Operation
	var isFile bool
	if w := c.dndTarget(); w != nil {
		acceptedMIME, chosenOp, isFile = c.negotiateDnDTarget(w)
	}
	changed := forceWire || !c.dndSentOffer || acceptedMIME != c.dndMIME || chosenOp != c.dndOp
	c.dndMIME = acceptedMIME
	c.dndOp = chosenOp
	c.dndIsFile = isFile
	if !changed {
		return
	}
	c.dndSentOffer = true
	c.dndOffer.Accept(c.dndSerial, acceptedMIME)

	var actions, pref uint32
	if acceptedMIME != "" {
		actions = core.DataDeviceManagerDndActionCopy | core.DataDeviceManagerDndActionMove
		pref = core.DataDeviceManagerDndActionCopy
		if chosenOp == transfer.Move {
			pref = core.DataDeviceManagerDndActionMove
		}
	}
	c.dndOffer.SetActions(actions, pref)
	c.b.flush()
}

func dndActionsForAllowed(allowed transfer.Operation) uint32 {
	var actions uint32
	if allowed&transfer.Copy != 0 {
		actions |= core.DataDeviceManagerDndActionCopy
	}
	if allowed&transfer.Move != 0 {
		actions |= core.DataDeviceManagerDndActionMove
	}
	if actions == 0 {
		actions = core.DataDeviceManagerDndActionCopy
	}
	return actions
}

func dndOpForAction(action uint32) transfer.Operation {
	switch action {
	case core.DataDeviceManagerDndActionCopy:
		return transfer.Copy
	case core.DataDeviceManagerDndActionMove:
		return transfer.Move
	default:
		return transfer.None
	}
}

func destroyDragIcon(icon *core.Surface, shm **wlshm.Ring) {
	if *shm != nil {
		(*shm).Close()
		*shm = nil
	}
	if !icon.IsZero() {
		_ = icon.Destroy()
		*icon = core.Surface{}
	}
}

func (c *wlClipboard) startDrag(w *window, req driver.DragRequest) {
	finishErr := func(err error) {
		if req.Done != nil {
			req.Done(transfer.Result{Canceled: true, Err: err})
		}
	}
	if w == nil || w.closed || w.surface.IsZero() || c.b == nil || c.b.dataDev == nil || !c.b.dataDev.HasDataDevice() {
		finishErr(driver.ErrUnsupported)
		return
	}
	c.cancelDrag(nil)

	mimes, err := collectTransferMIMEs(req.Data)
	if err != nil {
		if req.Session == "" {
			finishErr(err)
			return
		}
		mimes = map[string][]byte{}
	}
	if req.Session != "" {
		mimes[string(driver.DragSessionFormat)] = []byte(req.Session)
	}

	var iconSurf core.Surface
	var iconShm *wlshm.Ring
	if len(req.Preview) > 0 && req.Width > 0 && req.Height > 0 && !c.b.wl.Compositor.IsZero() && !c.b.wl.Shm.IsZero() {
		if s, err := c.b.wl.Compositor.CreateSurface(); err == nil {
			iconSurf = s
			iconShm = wlshm.NewRing(c.b.wl.Shm, 4)
		}
	}

	drag := &activeDrag{
		win:        w,
		req:        req,
		icon:       iconSurf,
		iconShm:    iconShm,
		buttonMask: c.b.lastPressButtonMask,
		done:       req.Done,
	}
	c.drag = drag

	serial := c.b.grabSerial()
	if serial == 0 {
		serial = c.b.lastButtonSerial
	}
	actions := dndActionsForAllowed(req.Operations.Allowed())
	src, err := c.b.dataDev.StartDrag(w.surface, iconSurf, mimes, actions, serial, wldata.DragSourceHandler{
		Cancelled: func() {
			c.finishDrag(drag, transfer.Result{Canceled: true})
		},
		Finished: func() {
			op := drag.action
			if op == transfer.None {
				op = transfer.Copy
			}
			c.finishDrag(drag, transfer.Result{Operation: op})
		},
		Action: func(action uint32) {
			drag.action = dndOpForAction(action)
		},
	})
	if err != nil {
		c.drag = nil
		destroyDragIcon(&drag.icon, &drag.iconShm)
		if errors.Is(err, wlx.ErrUnsupported) {
			finishErr(driver.ErrUnsupported)
		} else {
			finishErr(err)
		}
		return
	}
	drag.source = src

	if !iconSurf.IsZero() && iconShm != nil {
		// Attach and offset the drag icon buffer after start_drag assigns the
		// dnd-icon surface role so compositors such as Niri honor hotspot offsets.
		_ = iconShm.PresentOffset(iconSurf, req.Preview, req.Width*4, req.Width, req.Height, -req.HotX, -req.HotY, false, nil)
	}
	c.b.flush()
}

func (c *wlClipboard) cancelDrag(w *window) {
	if c.drag == nil || (w != nil && c.drag.win != w) {
		return
	}
	c.finishDrag(c.drag, transfer.Result{Canceled: true, Escaped: true})
}

func (c *wlClipboard) finishDrag(d *activeDrag, res transfer.Result) {
	if c.drag != d {
		return
	}
	c.drag = nil
	c.b.pointerButtons &^= d.buttonMask
	if d.source != nil {
		d.source.Destroy()
		d.source = nil
	}
	destroyDragIcon(&d.icon, &d.iconShm)
	if d.done != nil {
		done := d.done
		d.done = nil
		done(res)
	}
}
