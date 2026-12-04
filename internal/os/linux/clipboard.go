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
	proxy     uintptr
	isControl bool // true for zwlr_data_control_offer_v1
	mimes     []string
}

type activeDrag struct {
	win     *window
	source  uintptr
	icon    uintptr
	iconShm *shmSwapchain
	data    map[string][]byte
	action  transfer.Operation
	done    func(transfer.Result)
}

type wlClipboard struct {
	b *Backend

	offers      map[uintptr]*dataOffer
	selection   *dataOffer
	ownedSource uintptr
	ownedData   map[string][]byte
	ownedRel    func()
	watchFn     func()

	dndOffer  *dataOffer
	dndWindow *window
	dndX      float64
	dndY      float64
	dndSerial uint32
	dndIsFile bool
	dndMIME   string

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
	wl := b.wl
	b.dataDevice = wl.marshal(b.dataDeviceMgr, 1 /* get_data_device */, wl.ifaceDataDevice, wl.proxyGetVersion(b.dataDeviceMgr), 0,
		0, uint64(b.seat),
	)
	wl.listen(b.dataDevice, b.clip.handleDataDeviceEvent)
}

func (b *Backend) initDataControl() {
	if b.dataControlMgr == 0 || b.seat == 0 || b.dataControlDev != 0 {
		return
	}
	wl := b.wl
	b.dataControlDev = wl.marshal(b.dataControlMgr, 1 /* get_data_device */, wl.ifaceDataControlDevice, wl.proxyGetVersion(b.dataControlMgr), 0,
		0, uint64(b.seat),
	)
	wl.listen(b.dataControlDev, b.clip.handleDataControlEvent)
}

func (c *wlClipboard) registerOffer(p uintptr, isControl bool) {
	if p == 0 {
		return
	}
	off := &dataOffer{proxy: p, isControl: isControl}
	c.offers[p] = off
	c.b.wl.listen(p, func(op uint32, a []uint64) {
		if op == 0 && len(a) > 0 { // offer(mime_type)
			off.mimes = append(off.mimes, goString(argPtr(a[0])))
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
		if c.dndIsFile {
			c.dndWindow.send(driver.SurfaceEvent{Kind: driver.FileDragLeave})
		} else {
			c.dndWindow.send(driver.SurfaceEvent{Kind: driver.DataDragLeave})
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
			if c.dndIsFile {
				if raw, ok := c.readOffer(c.dndOffer, "text/uri-list"); ok {
					if files := parseURIList(string(raw)); len(files) > 0 {
						c.dndWindow.send(driver.SurfaceEvent{
							Kind:  driver.FileDrop,
							X:     c.dndX,
							Y:     c.dndY,
							Files: files,
						})
					}
				}
			} else if c.dndMIME != "" {
				if raw, ok := c.readOffer(c.dndOffer, c.dndMIME); ok {
					if f, ok := formatForMIME(c.dndMIME); ok {
						data := transfer.New(transfer.NewItem(transfer.Bytes(f, raw)))
						c.dndWindow.send(driver.SurfaceEvent{
							Kind: driver.DataDrop,
							X:    c.dndX,
							Y:    c.dndY,
							Drag: &driver.DataDragEvent{
								Data:      data,
								Formats:   []transfer.Format{f},
								Operation: transfer.Copy,
								Resolved:  true,
							},
						})
					}
				}
			}
			if wl.proxyGetVersion(c.dndOffer.proxy) >= 3 {
				wl.marshal(c.dndOffer.proxy, 3 /* finish */, 0, wl.proxyGetVersion(c.dndOffer.proxy), 0)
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
}

func (c *wlClipboard) acceptDnDOffer() {
	if c.dndOffer == nil || c.dndWindow == nil || c.dndWindow.h == nil || c.dndWindow.closed {
		return
	}
	var acceptedMIME string
	if slices.Contains(c.dndOffer.mimes, "text/uri-list") && c.dndWindow.h.SurfaceEvent(driver.SurfaceEvent{
		Kind: driver.FileDragOver,
		X:    c.dndX,
		Y:    c.dndY,
	}) == driver.OutcomeHandled {
		acceptedMIME = "text/uri-list"
		c.dndIsFile = true
	} else {
		c.dndIsFile = false
		var formats []transfer.Format
		var firstMIME string
		for _, m := range c.dndOffer.mimes {
			if f, ok := formatForMIME(m); ok {
				if firstMIME == "" {
					firstMIME = m
				}
				if !slices.Contains(formats, f) {
					formats = append(formats, f)
				}
			}
		}
		if len(formats) > 0 {
			ev := &driver.DataDragEvent{
				Formats:   formats,
				HasFiles:  slices.Contains(c.dndOffer.mimes, "text/uri-list"),
				Operation: transfer.Copy,
			}
			if c.dndWindow.h.SurfaceEvent(driver.SurfaceEvent{
				Kind: driver.DataDragOver,
				X:    c.dndX,
				Y:    c.dndY,
				Drag: ev,
			}) == driver.OutcomeHandled {
				acceptedMIME = firstMIME
			}
		}
	}
	c.dndMIME = acceptedMIME
	var mimePtr uintptr
	var cs []byte
	if acceptedMIME != "" {
		cs = cstring(acceptedMIME)
		mimePtr = uintptr(unsafe.Pointer(&cs[0]))
	}
	c.b.wl.marshal(c.dndOffer.proxy, 0 /* accept */, 0, c.b.wl.proxyGetVersion(c.dndOffer.proxy), 0,
		uint64(c.dndSerial), uint64(mimePtr),
	)
	runtime.KeepAlive(cs)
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
		if err != nil || u.Scheme != "file" || u.Path == "" {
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
	c.watchFn = changed
	return func() { c.watchFn = nil }, nil
}

func (c *wlClipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	want := formats
	if len(want) == 0 {
		want = c.Formats()
	}
	var reps []transfer.Representation
	for _, f := range want {
		for _, m := range mimesForFormat(f) {
			if c.hasMIME(m) {
				if raw, ok := c.readMIME(m); ok {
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

func collectTransferMIMEs(data transfer.Data) map[string][]byte {
	mimes := map[string][]byte{}
	for _, item := range data.Items() {
		for _, f := range item.Formats() {
			raw, err := item.Read(f)
			if err != nil {
				continue
			}
			for _, m := range mimesForFormat(f) {
				if _, exists := mimes[m]; !exists {
					mimes[m] = append([]byte(nil), raw...)
				}
			}
		}
	}
	return mimes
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
	useCtrl := c.b.dataControlMgr != 0 && c.b.dataControlDev != 0
	if !useCtrl && (c.b.dataDeviceMgr == 0 || c.b.dataDevice == 0) {
		return driver.ErrUnsupported
	}
	mimes := collectTransferMIMEs(data)
	if concealed {
		mimes["x-kde-passwordManagerHint"] = []byte("secret")
	}

	c.releaseOwned()

	wl := c.b.wl
	var src uintptr
	if useCtrl {
		src = wl.marshal(c.b.dataControlMgr, 0 /* create_data_source */, wl.ifaceDataControlSource, wl.proxyGetVersion(c.b.dataControlMgr), 0, 0)
	} else {
		src = wl.marshal(c.b.dataDeviceMgr, 0 /* create_data_source */, wl.ifaceDataSource, wl.proxyGetVersion(c.b.dataDeviceMgr), 0, 0)
	}
	if src == 0 {
		return errWayland("create_data_source failed")
	}
	c.ownedSource = src
	c.ownedData = mimes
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
		wl.marshal(c.b.dataControlDev, 0 /* set_selection */, 0, wl.proxyGetVersion(c.b.dataControlDev), 0, uint64(src))
	} else {
		wl.marshal(c.b.dataDevice, 1 /* set_selection */, 0, wl.proxyGetVersion(c.b.dataDevice), 0,
			uint64(src), uint64(c.b.lastInputSerial),
		)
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

	mimes := collectTransferMIMEs(req.Data)

	wl := c.b.wl
	src := wl.marshal(c.b.dataDeviceMgr, 0 /* create_data_source */, wl.ifaceDataSource, wl.proxyGetVersion(c.b.dataDeviceMgr), 0, 0)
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
		wl.marshal(src, 2 /* set_actions */, 0, wl.proxyGetVersion(src), 0, uint64(actions))
	}

	var iconSurf uintptr
	var iconShm *shmSwapchain
	if len(req.Preview) > 0 && req.Width > 0 && req.Height > 0 && c.b.compositor != 0 && c.b.shm != 0 {
		iconSurf = wl.marshal(c.b.compositor, 0 /* create_surface */, wl.ifaceSurface, wl.proxyGetVersion(c.b.compositor), 0, 0)
		if iconSurf != 0 {
			iconShm = newShmSwapchain()
			iconShm.present(wl, c.b.shm, iconSurf, req.Preview, req.Width*4, req.Width, req.Height, false, nil)
		}
	}

	drag := &activeDrag{
		win:     w,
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

	wl.marshal(c.b.dataDevice, 0 /* start_drag */, 0, wl.proxyGetVersion(c.b.dataDevice), 0,
		uint64(src),
		uint64(w.surface),
		uint64(iconSurf),
		uint64(c.b.lastButtonSerial),
	)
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
	avail := c.AvailableFormats()
	seen := map[transfer.Format]bool{}
	var out []transfer.Format
	for _, m := range avail {
		if f, ok := formatForMIME(m); ok && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func (*wlClipboard) Flush() error { return nil }
func (c *wlClipboard) Close() {
	c.cancelDrag(nil)
	c.clearDnD()
	if c.selection != nil {
		delete(c.offers, c.selection.proxy)
		destroyOffer(c.b.wl, c.selection)
		c.selection = nil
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
	if c.b.dataControlDev != 0 {
		c.b.wl.marshal(c.b.dataControlDev, 0 /* set_selection */, 0, c.b.wl.proxyGetVersion(c.b.dataControlDev), 0, 0)
		c.b.wl.displayFlush(c.b.display)
		return
	}
	if c.b.dataDevice != 0 {
		c.b.wl.marshal(c.b.dataDevice, 1 /* set_selection */, 0, c.b.wl.proxyGetVersion(c.b.dataDevice), 0,
			0, uint64(c.b.lastInputSerial),
		)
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
