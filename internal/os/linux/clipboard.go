//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"ekesti.dev/wlx"
	wldata "ekesti.dev/wlx/data"
	"ekesti.dev/wlx/proto/core"

	"ekesti.dev/etch/internal/os/driver"
	"ekesti.dev/etch/sys/transfer"
)

const (
	mimeTextUTF8        = "text/plain;charset=utf-8"
	mimeTextPlain       = "text/plain"
	mimeUTF8String      = "UTF8_STRING"
	mimeHTML            = "text/html"
	mimePNG             = "image/png"
	mimeURIList         = "text/uri-list"
	mimeKDEPasswordHint = "x-kde-passwordManagerHint"

	maxTransferReadDuration = 2 * time.Second
	maxTransferReadBytes    = int64(32 << 20)
	maxWildcardClipboardFmt = 16
	defaultDropInlineWait   = 25 * time.Millisecond
)

var (
	textMIMEs    = []string{mimeTextUTF8, mimeUTF8String, mimeTextPlain}
	htmlMIMEs    = []string{mimeHTML}
	pngMIMEs     = []string{mimePNG}
	uriListMIMEs = []string{mimeURIList}
)

type wlClipboard struct {
	b *Backend

	ownedData        map[string][]byte
	ownedTransfer    transfer.Data
	ownedRel         func()
	ownedGen         uint64
	ownedPending     bool // core wl_data_device selection submitted, awaiting compositor echo
	ownedStaleSerial bool // submitted without fresh in-focus post-selection serial

	coreSerialValid          bool
	coreSerialAfterSelection bool

	dataDevMgrName uint32
	hasDataDevMgr  bool
	dataDevMgrVer  uint32
	dataDeviceVer  uint32

	watchFn  func()
	watchGen uint64

	dndOffer           *wldata.Offer
	dndWindow          *window
	dndX               float64
	dndY               float64
	dndSerial          uint32
	dndIsFile          bool
	dndMIME            string
	dndOp              transfer.Operation
	dndAcceptedActions uint32
	dndPrefAction      uint32
	dndSentOffer       bool
	dndHasURIList      bool
	dndFormats         []transfer.Format
	dndFirstMIME       string
	dndFallbackMIME    string
	dndDragEv          driver.DataDragEvent

	pendingDrops   map[*pendingDrop]struct{}
	dropWG         sync.WaitGroup
	dropInlineWait time.Duration

	drag *activeDrag
}

// dataDeviceGlobalProxy observes wl_data_device_manager version bindings and
// removals while delegating directly to wldata.Device.
type dataDeviceGlobalProxy struct {
	clip *wlClipboard
	dev  *wldata.Device
}

func (p dataDeviceGlobalProxy) HandleGlobal(reg core.Registry, name uint32, iface string, ver uint32) bool {
	hadDev := p.dev.HasDataDevice()
	handled := p.dev.HandleGlobal(reg, name, iface, ver)
	if handled && p.clip != nil && iface == core.DataDeviceManagerInterface.Name {
		p.clip.onDataDeviceManagerBound(name, ver, !hadDev && p.dev.HasDataDevice())
	}
	return handled
}

func (p dataDeviceGlobalProxy) HandleGlobalRemove(name uint32) {
	p.dev.HandleGlobalRemove(name)
	if p.clip != nil {
		p.clip.onDataDeviceManagerRemoved(name)
	}
}

var _ driver.Clipboard = (*wlClipboard)(nil)

func newClipboard(b *Backend) *wlClipboard {
	return &wlClipboard{b: b}
}

func (c *wlClipboard) onDataDeviceManagerBound(name, ver uint32, createdDevice bool) {
	if c.hasDataDevMgr {
		return
	}
	var conn wlx.Transport
	if c.b != nil {
		conn = c.b.conn
	}
	clamped := wlx.ClampVersion(conn, &core.DataDeviceManagerInterface, ver, 3)
	c.dataDevMgrName = name
	c.hasDataDevMgr = true
	c.dataDevMgrVer = clamped
	if createdDevice {
		c.dataDeviceVer = clamped
	}
}

func (c *wlClipboard) onDataDeviceManagerRemoved(name uint32) {
	if c.hasDataDevMgr && c.dataDevMgrName == name {
		c.dataDevMgrName = 0
		c.hasDataDevMgr = false
		c.dataDevMgrVer = 0
	}
}

func (c *wlClipboard) onSeatBound() {
	if c.b != nil && c.b.dataDev != nil && c.b.dataDev.HasDataDevice() && c.hasDataDevMgr {
		c.dataDeviceVer = c.dataDevMgrVer
	}
}

func (c *wlClipboard) onSeatRemoved() {
	c.cancelDrag(nil)
	c.clearDnDState()
	c.cancelPendingDrops()
	c.dataDeviceVer = 0
	c.coreSerialValid = false
	c.coreSerialAfterSelection = false
}

func (c *wlClipboard) noteInputSerial(serial uint32) {
	if serial == 0 {
		return
	}
	c.coreSerialValid = true
	c.coreSerialAfterSelection = true
}

func (c *wlClipboard) onKeyboardLeave() {
	c.coreSerialValid = false
}

func (c *wlClipboard) hasDataControl() bool {
	return c.b != nil && c.b.dataDev != nil && c.b.dataDev.HasDataControl()
}

func (c *wlClipboard) hasEligibleCoreSerial() bool {
	if c.b == nil {
		return false
	}
	hasFocus := c.b.keyboardFocus != nil || c.b.chromeKeyboard != nil
	return hasFocus && c.coreSerialValid && c.coreSerialAfterSelection && c.b.lastInputSerial != 0
}

func (c *wlClipboard) canUseOwnedCache() bool {
	if c.ownedData == nil {
		return false
	}
	if !c.ownedPending {
		return true
	}
	return !c.ownedStaleSerial
}

func (c *wlClipboard) offerMatchesOwned(offer *wldata.Offer) bool {
	if offer == nil || len(c.ownedData) == 0 {
		return false
	}
	offered := offer.MIMEs()
	if len(offered) == 0 {
		return false
	}
	matched := 0
	seen := make(map[string]struct{}, len(c.ownedData))
	for _, m := range offered {
		if _, ok := c.ownedData[m]; !ok {
			return false
		}
		if _, dup := seen[m]; !dup {
			seen[m] = struct{}{}
			matched++
		}
	}
	return matched == len(c.ownedData)
}

func (c *wlClipboard) selection() *wldata.Offer {
	if c.b == nil || c.b.dataDev == nil {
		return nil
	}
	return c.b.dataDev.Selection()
}

func (c *wlClipboard) onSelectionChanged(offer *wldata.Offer) {
	if !c.hasDataControl() {
		if c.ownedData != nil {
			if c.ownedPending {
				if !c.ownedStaleSerial && offer != nil && c.offerMatchesOwned(offer) {
					c.ownedPending = false
				} else {
					c.ownedStaleSerial = true
					c.coreSerialAfterSelection = false
				}
			} else if offer != nil && !c.offerMatchesOwned(offer) {
				// Another client replaced the selection before cancelled arrived.
				c.ownedPending = true
				c.ownedStaleSerial = true
				c.coreSerialAfterSelection = false
			}
		} else if offer != nil {
			c.coreSerialAfterSelection = false
		}
	}
	if c.watchFn != nil {
		c.watchFn()
	}
}

// readMIMERawBudget returns the bytes for mime from the active selection within
// deadline and maxBytes without cloning ownedData; callers returning []byte to
// user code must clone when ownedData is active.
func (c *wlClipboard) readMIMERawBudget(mime string, deadline time.Time, maxBytes int64) ([]byte, error, bool) {
	if c.canUseOwnedCache() {
		b, ok := c.ownedData[mime]
		return b, nil, ok
	}
	sel := c.selection()
	if sel == nil || !sel.HasMIME(mime) {
		return nil, nil, false
	}
	rem := time.Until(deadline)
	if rem <= 0 || maxBytes <= 0 {
		return nil, wldata.ErrOfferTooLarge, false
	}
	raw, err := sel.ReadLimited(mime, rem, maxBytes)
	if err != nil {
		return nil, err, false
	}
	return raw, nil, true
}

func (c *wlClipboard) readMIMERaw(mime string) ([]byte, bool) {
	raw, _, ok := c.readMIMERawBudget(mime, time.Now().Add(maxTransferReadDuration), maxTransferReadBytes)
	return raw, ok
}

func (c *wlClipboard) readFirstMIMERaw(mimes []string) ([]byte, bool) {
	deadline := time.Now().Add(maxTransferReadDuration)
	for _, m := range mimes {
		if raw, _, ok := c.readMIMERawBudget(m, deadline, maxTransferReadBytes); ok {
			return raw, true
		}
		if !time.Now().Before(deadline) {
			break
		}
	}
	return nil, false
}

func (c *wlClipboard) clearOwnedFields() func() {
	c.ownedData = nil
	c.ownedTransfer = transfer.Data{}
	c.ownedPending = false
	c.ownedStaleSerial = false
	rel := c.ownedRel
	c.ownedRel = nil
	return rel
}

func (c *wlClipboard) releaseOwned() {
	if rel := c.clearOwnedFields(); rel != nil {
		rel()
	}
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
	return c.readDataBudget(formats, maxTransferReadDuration, maxTransferReadBytes)
}

func (c *wlClipboard) readDataBudget(formats []transfer.Format, timeout time.Duration, maxBytes int64) (transfer.Data, error) {
	if c.canUseOwnedCache() {
		if len(formats) == 0 {
			formats = c.ownedTransfer.Formats()
		}
		return c.ownedTransfer.Materialize(formats)
	}
	want := formats
	if len(want) == 0 {
		want = prioritizedFormats(c.Formats(), maxWildcardClipboardFmt)
	}
	deadline := time.Now().Add(timeout)
	remBytes := maxBytes
	var reps []transfer.Representation
	var cache map[string][]byte
	var firstReadErr error
	for _, f := range want {
		if !time.Now().Before(deadline) || remBytes <= 0 {
			break
		}
		for _, m := range mimesForFormat(f) {
			if raw, ok := cache[m]; ok {
				reps = append(reps, transfer.Bytes(f, raw))
				break
			}
			raw, err, ok := c.readMIMERawBudget(m, deadline, remBytes)
			if ok {
				if len(want) > 1 {
					if cache == nil {
						cache = make(map[string][]byte, len(want))
					}
					cache[m] = raw
				}
				remBytes -= int64(len(raw))
				reps = append(reps, transfer.Bytes(f, raw))
				break
			}
			if err != nil && firstReadErr == nil {
				firstReadErr = err
			}
			if !time.Now().Before(deadline) {
				break
			}
		}
	}
	if len(reps) == 0 {
		if firstReadErr != nil && errors.Is(firstReadErr, wldata.ErrOfferTooLarge) {
			return transfer.Data{}, firstReadErr
		}
		if len(formats) > 0 {
			return transfer.Data{}, transfer.ErrFormat
		}
		return transfer.Data{}, nil
	}
	return transfer.New(transfer.NewItem(reps...)), nil
}

func prioritizedFormats(fmts []transfer.Format, limit int) []transfer.Format {
	if len(fmts) <= limit || limit <= 0 {
		return fmts
	}
	out := make([]transfer.Format, 0, limit)
	for _, f := range fmts {
		if isStandardTransferFormat(f) && len(out) < limit {
			out = append(out, f)
		}
	}
	for _, f := range fmts {
		if !isStandardTransferFormat(f) && len(out) < limit {
			out = append(out, f)
		}
	}
	return out
}

func isStandardTransferFormat(f transfer.Format) bool {
	switch f {
	case transfer.Text, transfer.HTML, transfer.PNG, transfer.URIList, transfer.FileList:
		return true
	default:
		return false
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
		mimes[mimeKDEPasswordHint] = []byte("secret")
	}

	var relOnce sync.Once
	fireReleased := func() {
		if released != nil {
			relOnce.Do(released)
		}
	}

	pending := !c.hasDataControl()
	staleSerial := pending && !c.hasEligibleCoreSerial()

	// Snapshot previous ownership so a SetSelection error restores it intact,
	// while installing the new state before SetSelection so synchronous
	// prevCancel / reentrant WriteData calls never clobber the newer write.
	prevGen := c.ownedGen
	prevData := c.ownedData
	prevTransfer := c.ownedTransfer
	prevRel := c.ownedRel
	prevPending := c.ownedPending
	prevStale := c.ownedStaleSerial

	c.ownedGen++
	gen := c.ownedGen
	c.ownedData = mimes
	c.ownedTransfer = data
	c.ownedRel = fireReleased
	c.ownedPending = pending
	c.ownedStaleSerial = staleSerial

	err = c.b.dataDev.SetSelection(mimes, c.b.lastInputSerial, func() {
		if c.ownedGen == gen {
			c.clearOwnedFields()
		}
		fireReleased()
	})
	if err != nil {
		if c.ownedGen == gen {
			c.ownedGen = prevGen
			c.ownedData = prevData
			c.ownedTransfer = prevTransfer
			c.ownedRel = prevRel
			c.ownedPending = prevPending
			c.ownedStaleSerial = prevStale
		}
		if errors.Is(err, wlx.ErrUnsupported) {
			return driver.ErrUnsupported
		}
		return err
	}
	return nil
}

func (c *wlClipboard) Formats() []transfer.Format {
	if c.canUseOwnedCache() {
		return c.ownedTransfer.Formats()
	}
	return formatsFromMIMEs(c.AvailableFormats())
}

func (c *wlClipboard) Flush() error {
	if !c.canUseOwnedCache() && (c.b == nil || c.b.dataDev == nil || !c.b.dataDev.OwnsSelection() || c.ownedStaleSerial) {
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
	c.cancelPendingDrops()
	if c.b != nil && c.b.dataDev != nil {
		c.b.dataDev.Close()
	}
	c.releaseOwned()
	c.dropWG.Wait()
}

func (c *wlClipboard) ReadText() string {
	b, _ := c.readFirstMIMERaw(textMIMEs)
	return string(b)
}

func (c *wlClipboard) WriteText(text string) {
	_ = c.WriteData(transfer.TextData(text), false, nil)
}

func (c *wlClipboard) ReadHTML() string {
	b, _ := c.readFirstMIMERaw(htmlMIMEs)
	return string(b)
}

func (c *wlClipboard) WriteHTML(markup string) {
	_ = c.WriteData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(markup)),
		transfer.Bytes(transfer.Text, []byte(markup)),
	)), false, nil)
}

func (c *wlClipboard) ReadImage() []byte {
	b, ok := c.readFirstMIMERaw(pngMIMEs)
	if !ok {
		return nil
	}
	if c.canUseOwnedCache() {
		return bytes.Clone(b)
	}
	return b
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
	if c.canUseOwnedCache() {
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
		return textMIMEs
	case transfer.HTML:
		return htmlMIMEs
	case transfer.PNG:
		return pngMIMEs
	case transfer.URIList, transfer.FileList:
		return uriListMIMEs
	default:
		if s := string(f); s != "" {
			return []string{s}
		}
		return nil
	}
}

func formatForMIME(mime string) (transfer.Format, bool) {
	switch mime {
	case mimeTextUTF8, mimeTextPlain, mimeUTF8String:
		return transfer.Text, true
	case mimeHTML:
		return transfer.HTML, true
	case mimePNG:
		return transfer.PNG, true
	case mimeURIList:
		return transfer.URIList, true
	default:
		if strings.IndexByte(mime, '/') >= 0 {
			return transfer.Format(mime), true
		}
		return "", false
	}
}

// parseOfferMIMEs converts offered Wayland MIME strings to deduplicated
// transfer.Formats (expanding text/uri-list into URIList + FileList) and
// returns the first accepted MIME name.
func parseOfferMIMEs(avail []string, allowSessionMIME bool) (formats []transfer.Format, firstMIME string) {
	if len(avail) == 0 {
		return nil, ""
	}
	for _, m := range avail {
		if m == string(driver.DragSessionFormat) {
			if allowSessionMIME && firstMIME == "" {
				firstMIME = m
			}
			continue
		}
		f, ok := formatForMIME(m)
		if !ok {
			continue
		}
		if firstMIME == "" {
			firstMIME = m
		}
		if !slices.Contains(formats, f) {
			formats = append(formats, f)
		}
		if f == transfer.URIList && !slices.Contains(formats, transfer.FileList) {
			formats = append(formats, transfer.FileList)
		}
	}
	return formats, firstMIME
}

func formatsFromMIMEs(avail []string) []transfer.Format {
	formats, _ := parseOfferMIMEs(avail, false)
	return formats
}

func collectTransferMIMEs(data transfer.Data) (map[string][]byte, error) {
	fmts := data.Formats()
	mimes := make(map[string][]byte, len(fmts)*2+2)
	var firstErr error
	for _, f := range fmts {
		// transfer.Data.Read already returns a freshly owned slice.
		raw, err := data.Read(f)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, m := range mimesForFormat(f) {
			if _, exists := mimes[m]; !exists {
				mimes[m] = raw
			}
		}
	}
	if len(mimes) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return mimes, nil
}

func parseURIList(s string) []string {
	if !strings.Contains(s, "://") {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r\x00"))
		if line == "" || line[0] == '#' {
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
