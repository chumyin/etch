//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"bytes"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/ekesti/wlx"
	wldata "github.com/ekesti/wlx/data"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	mimeTextUTF8        = "text/plain;charset=utf-8"
	mimeTextPlain       = "text/plain"
	mimeUTF8String      = "UTF8_STRING"
	mimeHTML            = "text/html"
	mimePNG             = "image/png"
	mimeURIList         = "text/uri-list"
	mimeKDEPasswordHint = "x-kde-passwordManagerHint"
)

var (
	textMIMEs    = []string{mimeTextUTF8, mimeUTF8String, mimeTextPlain}
	htmlMIMEs    = []string{mimeHTML}
	pngMIMEs     = []string{mimePNG}
	uriListMIMEs = []string{mimeURIList}
)

type wlClipboard struct {
	b *Backend

	ownedData     map[string][]byte
	ownedTransfer transfer.Data
	ownedRel      func()
	ownedGen      uint64
	watchFn       func()
	watchGen      uint64

	dndOffer        *wldata.Offer
	dndWindow       *window
	dndX            float64
	dndY            float64
	dndSerial       uint32
	dndIsFile       bool
	dndMIME         string
	dndOp           transfer.Operation
	dndSentOffer    bool
	dndHasURIList   bool
	dndFormats      []transfer.Format
	dndFirstMIME    string
	dndFallbackMIME string
	dndDragEv       driver.DataDragEvent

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

// readMIMERaw returns the bytes for mime from the active selection without
// cloning ownedData; callers returning []byte to user code must clone when
// ownedData is active. Checks MIME advertisement before opening a pipe.
func (c *wlClipboard) readMIMERaw(mime string) ([]byte, bool) {
	if c.ownedData != nil {
		b, ok := c.ownedData[mime]
		return b, ok
	}
	sel := c.selection()
	if sel == nil || !sel.HasMIME(mime) {
		return nil, false
	}
	raw, err := sel.Read(mime, 0)
	if err != nil {
		return nil, false
	}
	return raw, true
}

func (c *wlClipboard) readFirstMIMERaw(mimes []string) ([]byte, bool) {
	for _, m := range mimes {
		if raw, ok := c.readMIMERaw(m); ok {
			return raw, true
		}
	}
	return nil, false
}

func (c *wlClipboard) releaseOwned() {
	c.ownedData = nil
	c.ownedTransfer = transfer.Data{}
	if rel := c.ownedRel; rel != nil {
		c.ownedRel = nil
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
	if c.ownedData != nil {
		if len(formats) == 0 {
			formats = c.ownedTransfer.Formats()
		}
		return c.ownedTransfer.Materialize(formats)
	}
	want := formats
	if len(want) == 0 {
		want = c.Formats()
	}
	var reps []transfer.Representation
	var cache map[string][]byte
	for _, f := range want {
		for _, m := range mimesForFormat(f) {
			if raw, ok := cache[m]; ok {
				reps = append(reps, transfer.Bytes(f, raw))
				break
			}
			if raw, ok := c.readMIMERaw(m); ok {
				if len(want) > 1 {
					if cache == nil {
						cache = make(map[string][]byte, len(want))
					}
					cache[m] = raw
				}
				reps = append(reps, transfer.Bytes(f, raw))
				break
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
	if c.ownedData != nil {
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
