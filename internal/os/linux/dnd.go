//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"sync/atomic"
	"time"

	"ekesti.dev/wlx"
	wldata "ekesti.dev/wlx/data"
	"ekesti.dev/wlx/proto/core"
	wlshm "ekesti.dev/wlx/shm"
	"golang.org/x/sys/unix"

	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/sys/transfer"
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

type dropMIMETarget struct {
	mime    string
	formats []transfer.Format
}

type dropPipe struct {
	target dropMIMETarget
	file   *os.File
}

type dropReadResult struct {
	reps []transfer.Representation
	fmts []transfer.Format
	raw  []byte
	ok   bool
}

type pendingDrop struct {
	offer     *wldata.Offer
	win       *window
	x, y      float64
	isFile    bool
	isV3      bool
	op        transfer.Operation
	pipes     []dropPipe
	doneCh    chan struct{}
	handedOff atomic.Bool
	canceled  atomic.Bool
	res       dropReadResult
}

var standardDropFormats = []transfer.Format{
	transfer.Text,
	transfer.HTML,
	transfer.PNG,
	transfer.URIList,
}

func (c *wlClipboard) dndTarget() *window {
	w := c.dndWindow
	if w == nil || w.h == nil || w.closed || (c.b != nil && c.b.modalBlocksWindow(w)) {
		return nil
	}
	return w
}

func (c *wlClipboard) dndOfferIsV3(offer *wldata.Offer) bool {
	if c.dataDeviceVer > 0 {
		return c.dataDeviceVer >= 3
	}
	if c.hasDataDevMgr {
		return c.dataDevMgrVer >= 3
	}
	return offer != nil && (offer.SourceActions() != 0 || offer.Action() != 0)
}

func (c *wlClipboard) supportsV3DragSource() bool {
	if c.hasDataDevMgr {
		return c.dataDevMgrVer >= 3
	}
	if c.dataDeviceVer > 0 {
		return c.dataDeviceVer >= 3
	}
	return true
}

func (c *wlClipboard) clearDnDState() {
	c.dndOffer = nil
	c.dndWindow = nil
	c.dndIsFile = false
	c.dndMIME = ""
	c.dndOp = transfer.None
	c.dndAcceptedActions = 0
	c.dndPrefAction = 0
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

func (c *wlClipboard) deliverDataDrop(w *window, x, y float64, data transfer.Data, fmts []transfer.Format, session string, op transfer.Operation) bool {
	ev := &driver.DataDragEvent{
		Offer:     transfer.Offer{Formats: fmts, Operations: op, Suggested: op},
		Data:      data,
		Formats:   fmts,
		Session:   session,
		Operation: op,
	}
	return w.send(driver.SurfaceEvent{
		Kind: driver.DataDrop,
		X:    x,
		Y:    y,
		Drag: ev,
	}) == driver.OutcomeHandled && ev.Operation == op && op != transfer.None
}

// selectDropMIMEs chooses the bounded set of offer MIMEs to read on drop:
// if wantFormats is non-empty (from window.SetDropFormats), only matching
// offered MIMEs are read; otherwise only standard recognized formats are read
// so untrusted arbitrary custom MIME advertisements are never blindly fetched.
func selectDropMIMEs(offer *wldata.Offer, wantFormats []transfer.Format) []dropMIMETarget {
	if offer == nil {
		return nil
	}
	explicit := len(wantFormats) > 0
	fmtsToCheck := wantFormats
	if !explicit {
		fmtsToCheck = standardDropFormats
	}
	var targets []dropMIMETarget
	mimeIdx := make(map[string]int, len(fmtsToCheck))
	seenFmt := make(map[transfer.Format]bool, len(fmtsToCheck))
	for _, f := range fmtsToCheck {
		if f == "" || f == driver.DragSessionFormat || seenFmt[f] {
			continue
		}
		var chosenMIME string
		for _, m := range mimesForFormat(f) {
			if m == string(driver.DragSessionFormat) {
				continue
			}
			if offer.HasMIME(m) {
				chosenMIME = m
				break
			}
		}
		if chosenMIME == "" {
			continue
		}
		seenFmt[f] = true
		addFmts := []transfer.Format{f}
		if f == transfer.URIList && !explicit && !seenFmt[transfer.FileList] {
			seenFmt[transfer.FileList] = true
			addFmts = append(addFmts, transfer.FileList)
		}
		if idx, ok := mimeIdx[chosenMIME]; ok {
			targets[idx].formats = append(targets[idx].formats, addFmts...)
		} else {
			mimeIdx[chosenMIME] = len(targets)
			targets = append(targets, dropMIMETarget{mime: chosenMIME, formats: addFmts})
		}
	}
	return targets
}

func readDropPipes(pipes []dropPipe, isFile bool, deadline time.Time, maxBytes int64, canceled *atomic.Bool) dropReadResult {
	defer func() {
		for _, p := range pipes {
			if p.file != nil {
				_ = p.file.Close()
			}
		}
	}()
	if maxBytes <= 0 {
		maxBytes = maxTransferReadBytes
	}
	readBounded := func(f *os.File, limitBytes int64) ([]byte, error) {
		if f == nil || limitBytes <= 0 || (canceled != nil && canceled.Load()) {
			return nil, os.ErrDeadlineExceeded
		}
		if !time.Now().Before(deadline) {
			return nil, os.ErrDeadlineExceeded
		}
		_ = f.SetReadDeadline(deadline)
		readLimit := limitBytes
		if readLimit < math.MaxInt64 {
			readLimit++
		}
		raw, err := io.ReadAll(io.LimitReader(f, readLimit))
		if err != nil {
			return nil, err
		}
		if int64(len(raw)) > limitBytes {
			return nil, wldata.ErrOfferTooLarge
		}
		return raw, nil
	}
	if isFile {
		if len(pipes) == 0 {
			return dropReadResult{}
		}
		raw, err := readBounded(pipes[0].file, maxBytes)
		if err != nil {
			return dropReadResult{}
		}
		return dropReadResult{raw: raw, ok: true}
	}

	remBytes := maxBytes
	var reps []transfer.Representation
	var fmts []transfer.Format
	for _, p := range pipes {
		if (canceled != nil && canceled.Load()) || !time.Now().Before(deadline) || remBytes <= 0 {
			break
		}
		raw, err := readBounded(p.file, remBytes)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, wldata.ErrOfferTooLarge) || (canceled != nil && canceled.Load()) {
				break
			}
			continue
		}
		remBytes -= int64(len(raw))
		for _, f := range p.target.formats {
			if slices.Contains(fmts, f) {
				continue
			}
			reps = append(reps, transfer.Bytes(f, raw))
			fmts = append(fmts, f)
		}
	}
	if len(reps) == 0 {
		return dropReadResult{}
	}
	return dropReadResult{reps: reps, fmts: fmts, ok: true}
}

func readOfferData(offer *wldata.Offer, wantFormats []transfer.Format) (transfer.Data, []transfer.Format, bool) {
	return readOfferDataBudget(offer, wantFormats, maxTransferReadDuration, maxTransferReadBytes)
}

func readOfferDataBudget(offer *wldata.Offer, wantFormats []transfer.Format, timeout time.Duration, maxBytes int64) (transfer.Data, []transfer.Format, bool) {
	targets := selectDropMIMEs(offer, wantFormats)
	if len(targets) == 0 {
		return transfer.Data{}, nil, false
	}
	pipes := make([]dropPipe, 0, len(targets))
	for _, tgt := range targets {
		f, err := offer.StartReceive(tgt.mime)
		if err != nil {
			continue
		}
		pipes = append(pipes, dropPipe{target: tgt, file: f})
	}
	if len(pipes) == 0 {
		return transfer.Data{}, nil, false
	}
	res := readDropPipes(pipes, false, time.Now().Add(timeout), maxBytes, nil)
	if !res.ok {
		return transfer.Data{}, nil, false
	}
	return transfer.New(transfer.NewItem(res.reps...)), res.fmts, true
}

func (c *wlClipboard) cancelPendingDrops() {
	for pd := range c.pendingDrops {
		delete(c.pendingDrops, pd)
		pd.canceled.Store(true)
		for _, p := range pd.pipes {
			if p.file != nil {
				_ = p.file.SetReadDeadline(time.Unix(1, 0))
			}
		}
		if pd.offer != nil {
			pd.offer.Destroy()
			pd.offer = nil
		}
	}
}

func (c *wlClipboard) completePendingDrop(pd *pendingDrop) {
	if pd == nil {
		return
	}
	if _, live := c.pendingDrops[pd]; !live {
		return
	}
	delete(c.pendingDrops, pd)
	offer := pd.offer
	pd.offer = nil
	if offer != nil {
		defer offer.Destroy()
	}
	if pd.canceled.Load() || (c.b != nil && c.b.Stopping()) {
		return
	}
	w := pd.win
	if w == nil || w.h == nil || w.closed || (c.b != nil && c.b.modalBlocksWindow(w)) {
		return
	}
	if !pd.res.ok {
		return
	}
	accepted := false
	if pd.isFile {
		if files := parseURIList(string(pd.res.raw)); len(files) > 0 {
			accepted = w.send(driver.SurfaceEvent{
				Kind:  driver.FileDrop,
				X:     pd.x,
				Y:     pd.y,
				Files: files,
			}) == driver.OutcomeHandled
		}
	} else {
		data := transfer.New(transfer.NewItem(pd.res.reps...))
		accepted = c.deliverDataDrop(w, pd.x, pd.y, data, pd.res.fmts, "", pd.op)
	}
	if accepted && pd.isV3 && offer != nil {
		offer.Finish()
		if c.b != nil {
			c.b.flush()
		}
	}
}

func (c *wlClipboard) onDnDDrop(offer *wldata.Offer) {
	if offer == nil {
		offer = c.dndOffer
	}
	w := c.dndTarget()
	x, y := c.dndX, c.dndY
	isFile := c.dndIsFile
	acceptedMIME := c.dndMIME
	acceptedActions := c.dndAcceptedActions
	dndOp := c.dndOp
	isV3 := c.dndOfferIsV3(offer)
	c.clearDnDState()

	if offer == nil || w == nil || acceptedMIME == "" {
		if offer != nil {
			offer.Destroy()
		}
		return
	}

	var dropOp transfer.Operation
	if isV3 {
		finalAction := offer.Action()
		dropOp = dndOpForAction(finalAction)
		if finalAction == 0 || dropOp == transfer.None || finalAction&acceptedActions == 0 {
			offer.Destroy()
			return
		}
		if srcActions := offer.SourceActions(); srcActions != 0 && finalAction&srcActions == 0 {
			offer.Destroy()
			return
		}
		if isFile && dropOp != transfer.Copy {
			offer.Destroy()
			return
		}
	} else {
		dropOp = defaultDnDOperation(dndOp)
		if dropOp == transfer.None {
			offer.Destroy()
			return
		}
	}

	if c.drag != nil {
		// Self-drop from our own process: deliver local transfer.Data directly
		// to preserve item boundaries and avoid deadlocking on pipe read.
		accepted := c.deliverDataDrop(w, x, y, c.drag.req.Data, c.drag.req.Data.Formats(), c.drag.req.Session, dropOp)
		if accepted && isV3 {
			offer.Finish()
			c.b.flush()
		}
		offer.Destroy()
		return
	}

	var targets []dropMIMETarget
	if isFile {
		targets = []dropMIMETarget{{mime: mimeURIList, formats: []transfer.Format{transfer.URIList}}}
	} else {
		targets = selectDropMIMEs(offer, w.dropFormats)
	}
	if len(targets) == 0 {
		offer.Destroy()
		return
	}

	pipes := make([]dropPipe, 0, len(targets))
	for _, tgt := range targets {
		f, err := offer.StartReceive(tgt.mime)
		if err != nil {
			continue
		}
		pipes = append(pipes, dropPipe{target: tgt, file: f})
	}
	if len(pipes) == 0 {
		offer.Destroy()
		return
	}

	flushWouldBlock := false
	if c.b != nil && c.b.conn != nil {
		if err := c.b.conn.TryFlush(); errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK) {
			flushWouldBlock = true
		}
	}

	pd := &pendingDrop{
		offer:  offer,
		win:    w,
		x:      x,
		y:      y,
		isFile: isFile,
		isV3:   isV3,
		op:     dropOp,
		pipes:  pipes,
		doneCh: make(chan struct{}),
	}
	if c.pendingDrops == nil {
		c.pendingDrops = map[*pendingDrop]struct{}{}
	}
	c.pendingDrops[pd] = struct{}{}

	deadline := time.Now().Add(maxTransferReadDuration)
	c.dropWG.Add(1)
	go func() {
		defer c.dropWG.Done()
		pd.res = readDropPipes(pd.pipes, pd.isFile, deadline, maxTransferReadBytes, &pd.canceled)
		if pd.handedOff.Swap(true) {
			close(pd.doneCh)
			if !pd.canceled.Load() && c.b != nil && c.b.loop != nil && !c.b.Stopping() {
				c.b.loop.Post(func() { c.completePendingDrop(pd) })
			}
			return
		}
		close(pd.doneCh)
	}()

	if c.b == nil || c.b.loop == nil {
		<-pd.doneCh
		c.completePendingDrop(pd)
		return
	}

	inlineWait := c.dropInlineWait
	if inlineWait == 0 {
		inlineWait = defaultDropInlineWait
	}
	if flushWouldBlock || inlineWait < 0 {
		if !pd.handedOff.Swap(true) {
			return
		}
		<-pd.doneCh
		c.completePendingDrop(pd)
		return
	}

	timer := time.NewTimer(inlineWait)
	select {
	case <-pd.doneCh:
		timer.Stop()
		c.completePendingDrop(pd)
	case <-timer.C:
		if !pd.handedOff.Swap(true) {
			return
		}
		<-pd.doneCh
		c.completePendingDrop(pd)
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

func dndOpsForActions(actions uint32) transfer.Operation {
	var ops transfer.Operation
	if actions&core.DataDeviceManagerDndActionCopy != 0 {
		ops |= transfer.Copy
	}
	if actions&core.DataDeviceManagerDndActionMove != 0 {
		ops |= transfer.Move
	}
	return ops
}

func dndActionsMaskForOps(ops transfer.Operation) uint32 {
	var actions uint32
	if ops&transfer.Copy != 0 {
		actions |= core.DataDeviceManagerDndActionCopy
	}
	if ops&transfer.Move != 0 {
		actions |= core.DataDeviceManagerDndActionMove
	}
	return actions
}

func dndActionForOp(op transfer.Operation) uint32 {
	switch op {
	case transfer.Copy:
		return core.DataDeviceManagerDndActionCopy
	case transfer.Move:
		return core.DataDeviceManagerDndActionMove
	default:
		return core.DataDeviceManagerDndActionNone
	}
}

func (c *wlClipboard) negotiateDnDTarget(w *window) (mime string, op transfer.Operation, isFile bool) {
	isV3 := c.dndOfferIsV3(c.dndOffer)
	var srcActions uint32
	if isV3 && c.dndOffer != nil {
		srcActions = c.dndOffer.SourceActions()
	}

	if c.drag == nil && c.dndHasURIList && (!isV3 || srcActions == 0 || srcActions&core.DataDeviceManagerDndActionCopy != 0) && w.send(driver.SurfaceEvent{
		Kind: driver.FileDragOver,
		X:    c.dndX,
		Y:    c.dndY,
	}) == driver.OutcomeHandled {
		return mimeURIList, transfer.Copy, true
	}

	offerFormats := c.dndFormats
	acceptedMIME := c.dndFirstMIME
	if c.drag == nil && len(w.dropFormats) > 0 {
		targets := selectDropMIMEs(c.dndOffer, w.dropFormats)
		if len(targets) == 0 {
			return "", transfer.None, false
		}
		offerFormats = make([]transfer.Format, 0, len(targets))
		for _, tgt := range targets {
			offerFormats = append(offerFormats, tgt.formats...)
		}
		acceptedMIME = targets[0].mime
	}
	if len(offerFormats) == 0 {
		return "", transfer.None, false
	}

	var ops transfer.Operation
	var suggested transfer.Operation
	switch {
	case c.drag != nil:
		ops = c.drag.req.Operations.Allowed()
	case isV3 && srcActions != 0:
		ops = dndOpsForActions(srcActions)
		if ops == transfer.None {
			return "", transfer.None, false
		}
	case isV3:
		ops = transfer.Copy | transfer.Move
	default:
		ops = transfer.Copy
	}
	if isV3 && c.dndOffer != nil {
		if actOp := dndOpForAction(c.dndOffer.Action()); actOp != transfer.None && ops&actOp != 0 {
			suggested = actOp
		}
	}

	defaultOp := suggested
	if defaultOp == transfer.None {
		defaultOp = defaultDnDOperation(ops)
	}
	c.dndDragEv = driver.DataDragEvent{
		Offer:     transfer.Offer{Formats: offerFormats, Operations: ops, Suggested: suggested},
		Formats:   offerFormats,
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
	if acceptedMIME == "" {
		acceptedMIME = c.dndFallbackMIME
	}
	chosenOp := c.dndDragEv.Operation & (transfer.Copy | transfer.Move)
	if chosenOp == transfer.None {
		return "", transfer.None, false
	}
	if isV3 && srcActions != 0 {
		chosenOp &= dndOpsForActions(srcActions)
		if chosenOp == transfer.None {
			return "", transfer.None, false
		}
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

	var actions, pref uint32
	if acceptedMIME != "" && chosenOp != transfer.None {
		actions = dndActionsMaskForOps(chosenOp)
		if srcActions := c.dndOffer.SourceActions(); srcActions != 0 {
			actions &= srcActions
		}
		if actions == 0 {
			acceptedMIME = ""
			chosenOp = transfer.None
			isFile = false
		} else {
			prefOp := defaultDnDOperation(dndOpsForActions(actions))
			if actOp := dndOpForAction(c.dndOffer.Action()); actOp != transfer.None && dndActionForOp(actOp)&actions != 0 {
				prefOp = actOp
			}
			pref = dndActionForOp(prefOp)
		}
	} else {
		acceptedMIME = ""
		chosenOp = transfer.None
		isFile = false
	}

	changed := forceWire || !c.dndSentOffer || acceptedMIME != c.dndMIME || chosenOp != c.dndOp || actions != c.dndAcceptedActions || pref != c.dndPrefAction
	c.dndMIME = acceptedMIME
	c.dndOp = chosenOp
	c.dndAcceptedActions = actions
	c.dndPrefAction = pref
	c.dndIsFile = isFile
	if !changed {
		return
	}
	c.dndSentOffer = true
	c.dndOffer.Accept(c.dndSerial, acceptedMIME)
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
	if w == nil || w.closed || w.surface.IsZero() || c.b == nil || c.b.dataDev == nil || !c.b.dataDev.HasDataDevice() || !c.supportsV3DragSource() {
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

	serial := c.b.lastPressSerial
	if serial == 0 {
		serial = c.b.grabSerial()
	}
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
