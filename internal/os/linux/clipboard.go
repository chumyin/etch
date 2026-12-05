//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/ekesti/wlx"
	wldata "github.com/ekesti/wlx/data"
	"github.com/ekesti/wlx/proto/core"
	wlshm "github.com/ekesti/wlx/shm"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

type activeDrag struct {
	win     *window
	req     driver.DragRequest
	source  *wldata.DragSource
	icon    core.Surface
	iconShm *wlshm.Ring
	action  transfer.Operation
	done    func(transfer.Result)
}

type wlClipboard struct {
	b *Backend

	ownedData     map[string][]byte
	ownedTransfer transfer.Data
	ownedRel      func()
	ownedGen      uint64
	watchFn       func()
	watchGen      uint64

	dndOffer  *wldata.Offer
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
	return &wlClipboard{b: b}
}

func (c *wlClipboard) selection() *wldata.Offer {
	if c.b == nil || c.b.dataDev == nil {
		return nil
	}
	return c.b.dataDev.Selection()
}

func (c *wlClipboard) onSelectionChanged(_ *wldata.Offer) {
	if c.watchFn != nil {
		c.watchFn()
	}
}

func (c *wlClipboard) onDnDEnter(serial uint32, surf core.Surface, x, y float64, offer *wldata.Offer) {
	c.clearDnDState()
	c.dndSerial = serial
	c.dndWindow = c.b.windows[surf.ID()]
	c.dndX = x
	c.dndY = y
	c.dndOffer = offer
	c.acceptDnDOffer()
}

func (c *wlClipboard) onDnDLeave() {
	if c.dndWindow != nil && c.dndOffer != nil {
		if c.dndIsFile {
			c.dndWindow.send(driver.SurfaceEvent{Kind: driver.FileDragLeave})
		} else {
			c.dndWindow.send(driver.SurfaceEvent{Kind: driver.DataDragLeave})
		}
	}
	c.clearDnDState()
}

func (c *wlClipboard) onDnDMotion(_ uint32, x, y float64) {
	c.dndX = x
	c.dndY = y
	c.acceptDnDOffer()
}

func (c *wlClipboard) onDnDDrop(offer *wldata.Offer) {
	if offer == nil {
		offer = c.dndOffer
	}
	if offer != nil {
		defer offer.Destroy()
	}
	if offer != nil && c.dndWindow != nil && c.dndWindow.h != nil && !c.dndWindow.closed {
		accepted := false
		op := c.dndOp
		if op == transfer.None {
			op = transfer.Copy
		}
		switch {
		case c.drag != nil:
			// Self-drop from our own process: deliver local transfer.Data directly
			// to preserve item boundaries and avoid deadlocking on pipe read.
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
			if raw, err := offer.Read("text/uri-list", 0); err == nil {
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
			for _, m := range offer.MIMEs() {
				if m == string(driver.DragSessionFormat) {
					continue
				}
				f, ok := formatForMIME(m)
				if !ok || seen[f] {
					continue
				}
				raw, err := offer.Read(m, 0)
				if err != nil {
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
		if accepted && c.dndMIME != "" {
			offer.Finish()
			c.b.flush()
		}
	}
	c.clearDnDState()
}

func (c *wlClipboard) clearDnDState() {
	c.dndOffer = nil
	c.dndWindow = nil
	c.dndIsFile = false
	c.dndMIME = ""
	c.dndOp = transfer.None
}

func (c *wlClipboard) acceptDnDOffer() {
	if c.dndOffer == nil || c.dndWindow == nil || c.dndWindow.h == nil || c.dndWindow.closed {
		return
	}
	mimes := c.dndOffer.MIMEs()
	var acceptedMIME string
	var chosenOp transfer.Operation
	if c.drag == nil && c.dndOffer.HasMIME("text/uri-list") && c.dndWindow.send(driver.SurfaceEvent{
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
		for _, m := range mimes {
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
				HasFiles:  c.dndOffer.HasMIME("text/uri-list"),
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
				if acceptedMIME == "" && len(mimes) > 0 {
					acceptedMIME = mimes[0]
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

func (c *wlClipboard) hasMIME(mime string) bool {
	if c.ownedData != nil {
		_, ok := c.ownedData[mime]
		return ok
	}
	return c.selection().HasMIME(mime)
}

func (c *wlClipboard) readMIME(mime string) ([]byte, bool) {
	if c.ownedData != nil {
		b, ok := c.ownedData[mime]
		if !ok {
			return nil, false
		}
		return append([]byte(nil), b...), true
	}
	sel := c.selection()
	if sel == nil {
		return nil, false
	}
	raw, err := sel.Read(mime, 0)
	if err != nil {
		return nil, false
	}
	return raw, true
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

func (c *wlClipboard) releaseOwned() {
	c.ownedData = nil
	c.ownedTransfer = transfer.Data{}
	if rel := c.ownedRel; rel != nil {
		c.ownedRel = nil
		rel()
	}
}

func (c *wlClipboard) WriteData(data transfer.Data, concealed bool, released func()) error {
	if len(data.Formats()) == 0 {
		c.Clear()
		if released != nil {
			released()
		}
		return nil
	}
	if c.b == nil || c.b.dataDev == nil || (!c.b.dataDev.HasDataControl() && !c.b.dataDev.HasDataDevice()) {
		return driver.ErrUnsupported
	}
	mimes, err := collectTransferMIMEs(data)
	if err != nil {
		return err
	}
	if concealed {
		mimes["x-kde-passwordManagerHint"] = []byte("secret")
	}

	var gen uint64
	err = c.b.dataDev.SetSelection(mimes, c.b.lastInputSerial, func() {
		if c.ownedGen == gen {
			c.releaseOwned()
		}
	})
	if err != nil {
		if errors.Is(err, wlx.ErrUnsupported) {
			return driver.ErrUnsupported
		}
		return err
	}
	c.ownedGen++
	gen = c.ownedGen
	c.ownedData = mimes
	c.ownedTransfer = data
	c.ownedRel = released
	return nil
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

	var actions uint32
	allowed := req.Operations.Allowed()
	if allowed&transfer.Copy != 0 {
		actions |= core.DataDeviceManagerDndActionCopy
	}
	if allowed&transfer.Move != 0 {
		actions |= core.DataDeviceManagerDndActionMove
	}
	if actions == 0 {
		actions = core.DataDeviceManagerDndActionCopy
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
		win:     w,
		req:     req,
		icon:    iconSurf,
		iconShm: iconShm,
		done:    req.Done,
	}
	c.drag = drag

	serial := c.b.grabSerial()
	if serial == 0 {
		serial = c.b.lastButtonSerial
	}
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
			switch action {
			case core.DataDeviceManagerDndActionCopy:
				drag.action = transfer.Copy
			case core.DataDeviceManagerDndActionMove:
				drag.action = transfer.Move
			default:
				drag.action = transfer.None
			}
		},
	})
	if err != nil {
		c.drag = nil
		if iconShm != nil {
			iconShm.Close()
		}
		if !iconSurf.IsZero() {
			_ = iconSurf.Destroy()
		}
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
	if d.source != nil {
		d.source.Destroy()
		d.source = nil
	}
	if d.iconShm != nil {
		d.iconShm.Close()
		d.iconShm = nil
	}
	if !d.icon.IsZero() {
		_ = d.icon.Destroy()
		d.icon = core.Surface{}
	}
	if d.done != nil {
		done := d.done
		d.done = nil
		done(res)
	}
}

func formatsFromMIMEs(avail []string) []transfer.Format {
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

func (c *wlClipboard) Formats() []transfer.Format {
	if c.ownedData != nil {
		return c.ownedTransfer.Formats()
	}
	return formatsFromMIMEs(c.AvailableFormats())
}

func (c *wlClipboard) Flush() error {
	if c.ownedData == nil && (c.b == nil || c.b.dataDev == nil || !c.b.dataDev.OwnsSelection()) {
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
	c.clearDnDState()
	if c.b != nil && c.b.dataDev != nil {
		c.b.dataDev.Close()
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
	if c.b != nil && c.b.dataDev != nil {
		c.b.dataDev.ClearSelection(c.b.lastInputSerial)
	}
	c.releaseOwned()
}

func (c *wlClipboard) AvailableFormats() []string {
	if c.ownedData != nil {
		out := make([]string, 0, len(c.ownedData))
		for m := range c.ownedData {
			out = append(out, m)
		}
		return out
	}
	return c.selection().MIMEs()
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
