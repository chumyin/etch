//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"io"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type dataOffer struct {
	proxy         uintptr
	isControl     bool // true for zwlr_data_control_offer_v1
	mimes         []string
	sourceActions uint32
	action        uint32
}

type activeDrag struct {
	win     *window
	req     driver.DragRequest
	source  uintptr
	icon    uintptr
	iconShm *shmSwapchain
	data    map[string][]byte
	action  transfer.Operation
	done    func(transfer.Result)
}

type wlClipboard struct {
	b *Backend

	offers        map[uintptr]*dataOffer
	selection     *dataOffer
	ownedSource   uintptr
	ownedData     map[string][]byte
	ownedTransfer transfer.Data
	ownedRel      func()
	watchFn       func()
	watchGen      uint64

	dndOffer  *dataOffer
	dndWindow *window
	dndX      float64
	dndY      float64
	dndSerial uint32
	dndIsFile bool
	dndMIME   string
	dndOp     transfer.Operation

	drag *activeDrag
}

var _ driver.Clipboard = (*wlClipboard)(nil)

func newClipboard(b *Backend) *wlClipboard {
	return &wlClipboard{
		b:      b,
		offers: map[uintptr]*dataOffer{},
	}
}

func (b *Backend) initDataDevice() {
	if b.dataDeviceMgr == 0 || b.seat == 0 || b.dataDevice != 0 {
		return
	}
	b.dataDevice = b.wl.create(b.dataDeviceMgr, 1 /* get_data_device */, b.wl.ifaceDataDevice, uint64(b.seat))
	b.wl.listen(b.dataDevice, b.clip.handleDataDeviceEvent)
}

func (b *Backend) initDataControl() {
	if b.dataControlMgr == 0 || b.seat == 0 || b.dataControlDev != 0 {
		return
	}
	iface := b.wl.ifaceDataControlDevice
	if b.dataControlExt {
		iface = b.wl.ifaceExtDataControlDevice
	}
	b.dataControlDev = b.wl.create(b.dataControlMgr, 1 /* get_data_device */, iface, uint64(b.seat))
	b.wl.listen(b.dataControlDev, b.clip.handleDataControlEvent)
}

func (c *wlClipboard) registerOffer(p uintptr, isControl bool) {
	if p == 0 {
		return
	}
	off := &dataOffer{proxy: p, isControl: isControl}
	c.offers[p] = off
	c.b.wl.listen(p, func(op uint32, a []uint64) {
		switch op {
		case 0: // offer(mime_type)
			if len(a) > 0 {
				off.mimes = append(off.mimes, goString(argPtr(a[0])))
			}
		case 1: // wl_data_offer.source_actions(source_actions) [v3]
			if !isControl && len(a) > 0 {
				off.sourceActions = argU32(a[0])
			}
		case 2: // wl_data_offer.action(dnd_action) [v3]
			if !isControl && len(a) > 0 {
				off.action = argU32(a[0])
			}
		}
	})
}

func (c *wlClipboard) setSelection(p uintptr) {
	if c.selection != nil && c.selection.proxy != p {
		delete(c.offers, c.selection.proxy)
		destroyOffer(c.b.wl, c.selection)
	}
	if p == 0 {
		c.selection = nil
	} else {
		c.selection = c.offers[p]
	}
	if c.watchFn != nil {
		c.watchFn()
	}
}

func (c *wlClipboard) dropOffer(p uintptr) {
	if p == 0 {
		return
	}
	off := c.offers[p]
	if off == nil || off == c.selection || off == c.dndOffer {
		return
	}
	delete(c.offers, p)
	destroyOffer(c.b.wl, off)
}

func (c *wlClipboard) handleDataControlEvent(opcode uint32, args []uint64) {
	switch opcode {
	case 0: // data_offer(id)
		if len(args) > 0 {
			c.registerOffer(argPtr(args[0]), true)
		}
	case 1: // selection(offer)
		var p uintptr
		if len(args) > 0 {
			p = argPtr(args[0])
		}
		c.setSelection(p)
	case 2: // finished
		c.b.wl.marshalDestroy(c.b.dataControlDev, 1 /* destroy */)
		c.b.dataControlDev = 0
	case 3: // primary_selection(offer)
		// Etch does not use primary selection; destroy the offer so it does not leak.
		if len(args) > 0 {
			c.dropOffer(argPtr(args[0]))
		}
	}
}

func destroyOffer(wl *wlLib, off *dataOffer) {
	if off == nil || off.proxy == 0 {
		return
	}
	if off.isControl {
		wl.marshalDestroy(off.proxy, 1 /* zwlr_data_control_offer_v1.destroy */)
	} else {
		wl.marshalDestroy(off.proxy, 2 /* wl_data_offer.destroy */)
	}
}

func (c *wlClipboard) handleDataDeviceEvent(opcode uint32, args []uint64) {
	wl := c.b.wl
	switch opcode {
	case 0: // data_offer(id)
		if len(args) > 0 {
			c.registerOffer(argPtr(args[0]), false)
		}
	case 1: // enter(serial, surface, x, y, offer)
		if len(args) < 5 {
			return
		}
		c.clearDnD()
		c.dndSerial = argU32(args[0])
		c.dndWindow = c.b.windows[argPtr(args[1])]
		c.dndX = argFixed(args[2])
		c.dndY = argFixed(args[3])
		c.dndOffer = c.offers[argPtr(args[4])]
		c.acceptDnDOffer()
	case 2: // leave
		if c.dndWindow != nil && c.dndOffer != nil {
			if c.dndIsFile {
				c.dndWindow.send(driver.SurfaceEvent{Kind: driver.FileDragLeave})
			} else {
				c.dndWindow.send(driver.SurfaceEvent{Kind: driver.DataDragLeave})
			}
		}
		c.clearDnD()
	case 3: // motion(time, x, y)
		if len(args) < 3 {
			return
		}
		c.dndX = argFixed(args[1])
		c.dndY = argFixed(args[2])
		c.acceptDnDOffer()
	case 4: // drop
		if c.dndOffer != nil && c.dndWindow != nil && c.dndWindow.h != nil && !c.dndWindow.closed {
			accepted := false
			op := c.dndOp
			if op == transfer.None {
				op = transfer.Copy
			}
			switch {
			case c.drag != nil:
				// Self-drop from our own process: deliver local transfer.Data directly
				// to preserve item boundaries and avoid deadlocking on readOffer.
				ev := &driver.DataDragEvent{
					Data:      c.drag.req.Data,
					Formats:   c.drag.req.Data.Formats(),
					Session:   c.drag.req.Session,
					Operation: op,
				}
				if c.dndWindow.send(driver.SurfaceEvent{
					Kind: driver.DataDrop,
					X:    c.dndX,
					Y:    c.dndY,
					Drag: ev,
				}) == driver.OutcomeHandled && ev.Operation != transfer.None {
					accepted = true
				}
			case c.dndIsFile:
				if raw, ok := c.readOffer(c.dndOffer, "text/uri-list"); ok {
					if files := parseURIList(string(raw)); len(files) > 0 {
						if c.dndWindow.send(driver.SurfaceEvent{
							Kind:  driver.FileDrop,
							X:     c.dndX,
							Y:     c.dndY,
							Files: files,
						}) == driver.OutcomeHandled {
							accepted = true
						}
					}
				}
			case c.dndMIME != "":
				// Read all offered supported MIMEs so multi-format external drops
				// (e.g. text/html + text/plain) preserve every representation.
				var reps []transfer.Representation
				var fmts []transfer.Format
				seen := map[transfer.Format]bool{}
				for _, m := range c.dndOffer.mimes {
					if m == string(driver.DragSessionFormat) {
						continue
					}
					f, ok := formatForMIME(m)
					if !ok || seen[f] {
						continue
					}
					raw, ok := c.readOffer(c.dndOffer, m)
					if !ok {
						continue
					}
					seen[f] = true
					reps = append(reps, transfer.Bytes(f, raw))
					fmts = append(fmts, f)
					if f == transfer.URIList && !seen[transfer.FileList] {
						seen[transfer.FileList] = true
						reps = append(reps, transfer.Bytes(transfer.FileList, raw))
						fmts = append(fmts, transfer.FileList)
					}
				}
				if len(reps) > 0 {
					data := transfer.New(transfer.NewItem(reps...))
					ev := &driver.DataDragEvent{
						Data:      data,
						Formats:   fmts,
						Operation: op,
					}
					if c.dndWindow.send(driver.SurfaceEvent{
						Kind: driver.DataDrop,
						X:    c.dndX,
						Y:    c.dndY,
						Drag: ev,
					}) == driver.OutcomeHandled && ev.Operation != transfer.None {
						accepted = true
					}
				}
			}
			// Wayland v3 forbids wl_data_offer.finish unless an action was negotiated
			// and a MIME type was accepted (otherwise invalid_finish protocol error).
			if accepted && c.dndMIME != "" && wl.proxyGetVersion(c.dndOffer.proxy) >= 3 && c.dndOffer.action != 0 {
				wl.call(c.dndOffer.proxy, 3 /* finish */)
			}
		}
		c.clearDnD()
	case 5: // selection(offer)
		var p uintptr
		if len(args) > 0 {
			p = argPtr(args[0])
		}
		if c.b.dataControlDev != 0 {
			// Prefer zwlr_data_control_device_v1 for selection tracking (works unfocused),
			// but still destroy the unused wl_data_offer so it does not leak proxies.
			c.dropOffer(p)
			return
		}
		c.setSelection(p)
	}
}

func (c *wlClipboard) clearDnD() {
	if c.dndOffer != nil {
		if c.selection == nil || c.selection.proxy != c.dndOffer.proxy {
			delete(c.offers, c.dndOffer.proxy)
			destroyOffer(c.b.wl, c.dndOffer)
		}
		c.dndOffer = nil
	}
	c.dndWindow = nil
	c.dndIsFile = false
	c.dndMIME = ""
	c.dndOp = transfer.None
}

func (c *wlClipboard) acceptDnDOffer() {
	if c.dndOffer == nil || c.dndWindow == nil || c.dndWindow.h == nil || c.dndWindow.closed {
		return
	}
	var acceptedMIME string
	var chosenOp transfer.Operation
	if c.drag == nil && slices.Contains(c.dndOffer.mimes, "text/uri-list") && c.dndWindow.send(driver.SurfaceEvent{
		Kind: driver.FileDragOver,
		X:    c.dndX,
		Y:    c.dndY,
	}) == driver.OutcomeHandled {
		acceptedMIME = "text/uri-list"
		c.dndIsFile = true
		chosenOp = transfer.Copy
	} else {
		c.dndIsFile = false
		var formats []transfer.Format
		var firstMIME string
		for _, m := range c.dndOffer.mimes {
			if m == string(driver.DragSessionFormat) {
				if c.drag != nil && firstMIME == "" {
					firstMIME = m
				}
				continue
			}
			if f, ok := formatForMIME(m); ok {
				if firstMIME == "" {
					firstMIME = m
				}
				if !slices.Contains(formats, f) {
					formats = append(formats, f)
				}
			}
		}
		if c.drag != nil {
			formats = c.drag.req.Data.Formats()
		}
		if len(formats) > 0 {
			ev := &driver.DataDragEvent{
				Formats:   formats,
				HasFiles:  slices.Contains(c.dndOffer.mimes, "text/uri-list"),
				Operation: transfer.Copy,
			}
			if c.drag != nil {
				ev.Data = c.drag.req.Data
				ev.Session = c.drag.req.Session
			}
			if c.dndWindow.send(driver.SurfaceEvent{
				Kind: driver.DataDragOver,
				X:    c.dndX,
				Y:    c.dndY,
				Drag: ev,
			}) == driver.OutcomeHandled {
				acceptedMIME = firstMIME
				if acceptedMIME == "" && len(c.dndOffer.mimes) > 0 {
					acceptedMIME = c.dndOffer.mimes[0]
				}
				chosenOp = ev.Operation
				if chosenOp == transfer.None {
					chosenOp = transfer.Copy
				}
			}
		}
	}
	c.dndMIME = acceptedMIME
	c.dndOp = chosenOp
	var mimePtr uintptr
	var pin runtime.Pinner
	if acceptedMIME != "" {
		cs := cstring(acceptedMIME)
		pin.Pin(&cs[0])
		mimePtr = uintptr(unsafe.Pointer(&cs[0]))
	}
	ver := c.b.wl.proxyGetVersion(c.dndOffer.proxy)
	c.b.wl.call(c.dndOffer.proxy, 0 /* accept */, uint64(c.dndSerial), uint64(mimePtr))
	pin.Unpin()
	if ver >= 3 {
		var actions, pref uint32
		if acceptedMIME != "" {
			actions = 1 | 2 // COPY | MOVE
			pref = 1        // COPY
			if chosenOp == transfer.Move {
				pref = 2 // MOVE
			}
		}
		c.b.wl.call(c.dndOffer.proxy, 4 /* set_actions */, uint64(actions), uint64(pref))
	}
	c.b.wl.displayFlush(c.b.display)
}

func parseURIList(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Path == "" || (u.Host != "" && u.Host != "localhost") || strings.ContainsRune(u.Path, 0) {
			continue
		}
		out = append(out, u.Path)
	}
	return out
}

func (c *wlClipboard) readOffer(off *dataOffer, mime string) ([]byte, bool) {
	if off == nil || off.proxy == 0 {
		return nil, false
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, false
	}
	recvOp := uint32(1) // wl_data_offer.receive
	if off.isControl {
		recvOp = 0 // zwlr_data_control_offer_v1.receive
	}
	c.b.wl.marshalStr(off.proxy, recvOp, mime, uint64(w.Fd()))
	c.b.wl.displayFlush(c.b.display)
	_ = w.Close()

	// Guard against misbehaving external clipboard owners that never close the write end.
	_ = r.SetReadDeadline(time.Now().Add(2 * time.Second))
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		return nil, false
	}
	return data, true
}

func (c *wlClipboard) hasMIME(mime string) bool {
	if c.ownedData != nil {
		_, ok := c.ownedData[mime]
		return ok
	}
	return c.selection != nil && slices.Contains(c.selection.mimes, mime)
}

func (c *wlClipboard) readMIME(mime string) ([]byte, bool) {
	if c.ownedData != nil {
		b, ok := c.ownedData[mime]
		if !ok {
			return nil, false
		}
		return append([]byte(nil), b...), true
	}
	if c.selection == nil {
		return nil, false
	}
	return c.readOffer(c.selection, mime)
}

func (c *wlClipboard) WatchChanges(changed func()) (func(), error) {
	c.watchGen++
	gen := c.watchGen
	c.watchFn = changed
	return func() {
		if c.watchGen == gen {
			c.watchFn = nil
		}
	}, nil
}

func (c *wlClipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	if c.ownedData != nil {
		want := formats
		if len(want) == 0 {
			want = c.ownedTransfer.Formats()
		}
		return c.ownedTransfer.Materialize(want)
	}
	want := formats
	if len(want) == 0 {
		want = c.Formats()
	}
	var reps []transfer.Representation
	cache := map[string][]byte{}
	for _, f := range want {
		for _, m := range mimesForFormat(f) {
			if raw, ok := cache[m]; ok {
				reps = append(reps, transfer.Bytes(f, append([]byte(nil), raw...)))
				break
			}
			if c.hasMIME(m) {
				if raw, ok := c.readMIME(m); ok {
					cache[m] = raw
					reps = append(reps, transfer.Bytes(f, raw))
					break
				}
			}
		}
	}
	if len(reps) == 0 {
		if len(formats) > 0 {
			return transfer.Data{}, transfer.ErrFormat
		}
		return transfer.Data{}, nil
	}
	return transfer.New(transfer.NewItem(reps...)), nil
}

func collectTransferMIMEs(data transfer.Data) (map[string][]byte, error) {
	mimes := map[string][]byte{}
	var firstErr error
	for _, f := range data.Formats() {
		raw, err := data.Read(f)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, m := range mimesForFormat(f) {
			if _, exists := mimes[m]; !exists {
				mimes[m] = append([]byte(nil), raw...)
			}
		}
	}
	if len(mimes) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return mimes, nil
}

func writeAllFD(fd int, payload []byte) {
	for len(payload) > 0 {
		n, err := unix.Write(fd, payload)
		if n > 0 {
			payload = payload[n:]
		}
		if err == unix.EINTR {
			continue
		}
		if err == unix.EAGAIN {
			pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
			ready, perr := unix.Poll(pfd, 2000)
			if perr == unix.EINTR {
				continue
			}
			if perr != nil || ready <= 0 || pfd[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				break
			}
			continue
		}
		if err != nil || n == 0 {
			break
		}
	}
}

func serveDataSend(payload []byte, fd int) {
	go func() {
		writeAllFD(fd, payload)
		_ = unix.Close(fd)
	}()
}

func (c *wlClipboard) WriteData(data transfer.Data, concealed bool, released func()) error {
	if len(data.Formats()) == 0 {
		c.Clear()
		if released != nil {
			released()
		}
		return nil
	}
	useCtrl := c.b.dataControlMgr != 0 && c.b.dataControlDev != 0
	if !useCtrl && (c.b.dataDeviceMgr == 0 || c.b.dataDevice == 0) {
		return driver.ErrUnsupported
	}
	mimes, err := collectTransferMIMEs(data)
	if err != nil {
		return err
	}
	if concealed {
		mimes["x-kde-passwordManagerHint"] = []byte("secret")
	}

	c.releaseOwned()

	wl := c.b.wl
	var src uintptr
	if useCtrl {
		iface := wl.ifaceDataControlSource
		if c.b.dataControlExt {
			iface = wl.ifaceExtDataControlSource
		}
		src = wl.marshal(c.b.dataControlMgr, 0 /* create_data_source */, iface, 1, 0, 0)
	} else {
		src = wl.create(c.b.dataDeviceMgr, 0 /* create_data_source */, wl.ifaceDataSource)
	}
	if src == 0 {
		return errWayland("create_data_source failed")
	}
	c.ownedSource = src
	c.ownedData = mimes
	c.ownedTransfer = data
	c.ownedRel = released

	for m := range mimes {
		wl.marshalStr(src, 0 /* offer */, m)
	}

	sendOp := uint32(1)   // wl_data_source.send
	cancelOp := uint32(2) // wl_data_source.cancelled
	if useCtrl {
		sendOp = 0   // zwlr_data_control_source_v1.send
		cancelOp = 1 // zwlr_data_control_source_v1.cancelled
	}

	wl.listen(src, func(opcode uint32, args []uint64) {
		switch opcode {
		case sendOp: // send(mime_type, fd)
			if len(args) >= 2 {
				serveDataSend(c.ownedData[goString(argPtr(args[0]))], int(argI32(args[1])))
			}
		case cancelOp: // cancelled
			if c.ownedSource == src {
				c.releaseOwned()
			}
		}
	})

	if useCtrl {
		wl.call(c.b.dataControlDev, 0 /* set_selection */, uint64(src))
	} else {
		wl.call(c.b.dataDevice, 1 /* set_selection */, uint64(src), uint64(c.b.lastInputSerial))
	}
	wl.displayFlush(c.b.display)
	return nil
}

func (c *wlClipboard) releaseOwned() {
	if c.ownedSource != 0 {
		c.b.wl.marshalDestroy(c.ownedSource, 1 /* destroy */)
		c.ownedSource = 0
	}
	c.ownedData = nil
	c.ownedTransfer = transfer.Data{}
	if rel := c.ownedRel; rel != nil {
		c.ownedRel = nil
		rel()
	}
}

func (c *wlClipboard) startDrag(w *window, req driver.DragRequest) {
	finishErr := func(err error) {
		if req.Done != nil {
			req.Done(transfer.Result{Canceled: true, Err: err})
		}
	}
	if w == nil || w.closed || w.surface == 0 || c.b.dataDeviceMgr == 0 || c.b.dataDevice == 0 {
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

	wl := c.b.wl
	src := wl.create(c.b.dataDeviceMgr, 0 /* create_data_source */, wl.ifaceDataSource)
	if src == 0 {
		finishErr(errWayland("create_data_source failed"))
		return
	}
	for m := range mimes {
		wl.marshalStr(src, 0 /* offer */, m)
	}
	if wl.proxyGetVersion(src) >= 3 {
		var actions uint32
		allowed := req.Operations.Allowed()
		if allowed&transfer.Copy != 0 {
			actions |= 1 // WL_DATA_DEVICE_MANAGER_DND_ACTION_COPY
		}
		if allowed&transfer.Move != 0 {
			actions |= 2 // WL_DATA_DEVICE_MANAGER_DND_ACTION_MOVE
		}
		if actions == 0 {
			actions = 1
		}
		wl.call(src, 2 /* set_actions */, uint64(actions))
	}

	var iconSurf uintptr
	var iconShm *shmSwapchain
	if len(req.Preview) > 0 && req.Width > 0 && req.Height > 0 && c.b.compositor != 0 && c.b.shm != 0 {
		iconSurf = wl.create(c.b.compositor, 0 /* create_surface */, wl.ifaceSurface)
		if iconSurf != 0 {
			iconShm = newShmSwapchain()
		}
	}

	drag := &activeDrag{
		win:     w,
		req:     req,
		source:  src,
		icon:    iconSurf,
		iconShm: iconShm,
		data:    mimes,
		done:    req.Done,
	}
	c.drag = drag

	wl.listen(src, func(opcode uint32, args []uint64) {
		switch opcode {
		case 1: // send(mime_type, fd)
			if len(args) >= 2 {
				serveDataSend(drag.data[goString(argPtr(args[0]))], int(argI32(args[1])))
			}
		case 2: // cancelled
			c.finishDrag(drag, transfer.Result{Canceled: true})
		case 4: // dnd_finished
			op := drag.action
			if op == transfer.None {
				op = transfer.Copy
			}
			c.finishDrag(drag, transfer.Result{Operation: op})
		case 5: // action(dnd_action)
			if len(args) > 0 {
				switch argU32(args[0]) {
				case 1:
					drag.action = transfer.Copy
				case 2:
					drag.action = transfer.Move
				default:
					drag.action = transfer.None
				}
			}
		}
	})

	serial := c.b.grabSerial()
	if serial == 0 {
		serial = c.b.lastButtonSerial
	}
	wl.call(c.b.dataDevice, 0, /* start_drag */
		uint64(src),
		uint64(w.surface),
		uint64(iconSurf),
		uint64(serial),
	)
	if iconSurf != 0 && iconShm != nil {
		// Attach and offset the drag icon buffer after start_drag assigns the
		// dnd-icon surface role so compositors such as Niri honor hotspot offsets.
		iconShm.presentOffset(wl, c.b.shm, iconSurf, req.Preview, req.Width*4, req.Width, req.Height, -req.HotX, -req.HotY, false, nil)
	}
	wl.displayFlush(c.b.display)
}

func (c *wlClipboard) cancelDrag(w *window) {
	if c.drag == nil {
		return
	}
	if w != nil && c.drag.win != w {
		return
	}
	c.finishDrag(c.drag, transfer.Result{Canceled: true, Escaped: true})
}

func (c *wlClipboard) finishDrag(d *activeDrag, res transfer.Result) {
	if c.drag != d {
		return
	}
	c.drag = nil
	c.b.pointerButtons = 0
	wl := c.b.wl
	if d.source != 0 {
		wl.marshalDestroy(d.source, 1 /* destroy */)
		d.source = 0
	}
	if d.iconShm != nil {
		d.iconShm.destroy(wl)
		d.iconShm = nil
	}
	if d.icon != 0 {
		wl.marshalDestroy(d.icon, 0 /* destroy */)
		d.icon = 0
	}
	if d.done != nil {
		done := d.done
		d.done = nil
		done(res)
	}
}

func (c *wlClipboard) Formats() []transfer.Format {
	if c.ownedData != nil {
		return c.ownedTransfer.Formats()
	}
	avail := c.AvailableFormats()
	seen := map[transfer.Format]bool{}
	var out []transfer.Format
	for _, m := range avail {
		if m == string(driver.DragSessionFormat) {
			continue
		}
		if f, ok := formatForMIME(m); ok {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
			if f == transfer.URIList && !seen[transfer.FileList] {
				seen[transfer.FileList] = true
				out = append(out, transfer.FileList)
			}
		}
	}
	return out
}

func (c *wlClipboard) Flush() error {
	if c.ownedSource == 0 {
		return nil
	}
	m, err := c.ownedTransfer.Materialize(c.ownedTransfer.Formats())
	if err != nil {
		return err
	}
	c.ownedTransfer = m
	return driver.ErrClipboardPersistence
}
func (c *wlClipboard) Close() {
	c.cancelDrag(nil)
	c.clearDnD()
	c.selection = nil
	for p, off := range c.offers {
		delete(c.offers, p)
		destroyOffer(c.b.wl, off)
	}
	c.releaseOwned()
}

func (c *wlClipboard) ReadText() string {
	for _, m := range []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"} {
		if c.hasMIME(m) {
			if b, ok := c.readMIME(m); ok {
				return string(b)
			}
		}
	}
	return ""
}

func (c *wlClipboard) WriteText(text string) {
	_ = c.WriteData(transfer.TextData(text), false, nil)
}

func (c *wlClipboard) ReadHTML() string {
	if !c.hasMIME("text/html") {
		return ""
	}
	if b, ok := c.readMIME("text/html"); ok {
		return string(b)
	}
	return ""
}

func (c *wlClipboard) WriteHTML(markup string) {
	_ = c.WriteData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(markup)),
		transfer.Bytes(transfer.Text, []byte(markup)),
	)), false, nil)
}

func (c *wlClipboard) ReadImage() []byte {
	if !c.hasMIME("image/png") {
		return nil
	}
	if b, ok := c.readMIME("image/png"); ok {
		return b
	}
	return nil
}

func (c *wlClipboard) WriteImage(png []byte) error {
	return c.WriteData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, png))), false, nil)
}

func (c *wlClipboard) Clear() {
	c.releaseOwned()
	if c.selection != nil {
		delete(c.offers, c.selection.proxy)
		destroyOffer(c.b.wl, c.selection)
		c.selection = nil
	}
	if c.b.dataControlDev != 0 {
		c.b.wl.call(c.b.dataControlDev, 0 /* set_selection */, 0)
		c.b.wl.displayFlush(c.b.display)
		return
	}
	if c.b.dataDevice != 0 {
		c.b.wl.call(c.b.dataDevice, 1 /* set_selection */, 0, uint64(c.b.lastInputSerial))
		c.b.wl.displayFlush(c.b.display)
	}
}

func (c *wlClipboard) AvailableFormats() []string {
	if c.ownedData != nil {
		out := make([]string, 0, len(c.ownedData))
		for m := range c.ownedData {
			out = append(out, m)
		}
		return out
	}
	if c.selection == nil {
		return nil
	}
	return append([]string(nil), c.selection.mimes...)
}

func mimesForFormat(f transfer.Format) []string {
	switch f {
	case transfer.Text:
		return []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING"}
	case transfer.HTML:
		return []string{"text/html"}
	case transfer.PNG:
		return []string{"image/png"}
	case transfer.URIList, transfer.FileList:
		return []string{"text/uri-list"}
	default:
		if s := string(f); s != "" {
			return []string{s}
		}
		return nil
	}
}

func formatForMIME(mime string) (transfer.Format, bool) {
	switch mime {
	case "text/plain;charset=utf-8", "text/plain", "UTF8_STRING":
		return transfer.Text, true
	case "text/html":
		return transfer.HTML, true
	case "image/png":
		return transfer.PNG, true
	case "text/uri-list":
		return transfer.URIList, true
	default:
		if strings.Contains(mime, "/") {
			return transfer.Format(mime), true
		}
		return "", false
	}
}
