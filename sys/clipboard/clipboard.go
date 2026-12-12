// Package clipboard reads, writes, flushes, and watches the system clipboard.
package clipboard

import (
	"bytes"
	"errors"
	"image/png"
	"slices"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/sys/transfer"
)

// Options configures a clipboard write: the lifetime of its
// providers, and whether its content is confidential.
type Options struct {
	// OnRelease runs once on the main thread after native providers are no
	// longer needed: replacement, Clear, Flush, or application shutdown.
	// The system may also finish providers after fetching all their data.
	// It is scheduled after the native callback returns and may safely write
	// a new clipboard. It does not run when Write fails. Closing a window
	// does not release the application-owned clipboard.
	OnRelease func()
	// Concealed marks the content as confidential, such as a password, for
	// the clipboard managers that read the platform's mark; what they do
	// with it, such as leaving it out of their histories, is theirs. macOS
	// adds nspasteboard.org's org.nspasteboard.ConcealedType to every item
	// and writes for the current host only, which keeps the content off
	// Universal Clipboard; Windows adds
	// ExcludeClipboardContentFromMonitorProcessing, which keeps it out of
	// the clipboard history and off the user's other devices; Linux offers
	// KDE's x-kde-passwordManagerHint. Browsers have no such mark. Flush
	// keeps the marks. The content stays on the clipboard until the app
	// replaces or clears it.
	Concealed bool
}

// ErrReentrant means a provider tried to access the clipboard.
// Providers may return prepared bytes, but must not read or replace the
// clipboard while the system is requesting their representation.
var ErrReentrant = errors.New("etch: clipboard access from a clipboard provider")

// ErrChanged means ownership changed while a read was in progress.
var ErrChanged = driver.ErrClipboardChanged

// ErrPersistence means the desktop cannot store clipboard data
// after the owning application exits. Providers have still been materialized.
var ErrPersistence = driver.ErrClipboardPersistence

var errNotInitialized = errors.New("etch: clipboard requires package etch to be initialized")

func needsApp(call string) {
	if host.NeedsApp != nil {
		host.NeedsApp(call)
	}
}

func hostReady() bool {
	return host.Backend != nil && host.OnMain != nil && host.IsMainThread != nil && host.Backend() != nil
}

func init() {
	host.ClipboardFlush = Flush
	host.ClipboardStop = func() { clipboardStopped = true }
}

// Clipboard state is main-thread only. User release hooks are deferred until
// native callbacks unwind, including callbacks made during Write itself.
type clipboardLifetime struct {
	armed, released, notified bool
	onRelease                 func()
}

func (l *clipboardLifetime) release() {
	l.released = true
	if l.armed && !l.notified {
		l.notified = true
		if fn := l.onRelease; fn != nil {
			l.onRelease = nil
			if clipboardOperations != 0 {
				clipboardReleases = append(clipboardReleases, fn)
			} else {
				queueClipboardRelease(fn)
			}
		}
	}
}

var clipboardProviding, clipboardStopped bool

// clipboardOperations tracks active native clipboard calls; releases and change
// notifications wait until the outer operation unwinds.
var clipboardOperations int
var clipboardReleases []func()

func clipboardBusy() bool { return clipboardStopped || clipboardOperations != 0 }

func queueClipboardRelease(fn func()) {
	if host.PostMain == nil || !host.PostMain(fn) {
		// Native shutdown can end a nested operation before it unwinds.
		// The loop can no longer deliver hooks, but their resources still
		// need cleanup. Clipboard methods already reject stopped-loop work.
		fn()
	}
}

// Native reads/storage may pump nested event loops (notably GTK store).
// Release hooks wait for the complete outer clipboard operation, so a hook
// replacing the clipboard cannot interfere with an unfinished native flush.
func withClipboardOperation(fn func()) {
	clipboardOperations++
	defer func() {
		clipboardOperations--
		if clipboardOperations == 0 {
			pending := clipboardReleases
			clipboardReleases = nil
			for _, release := range pending {
				queueClipboardRelease(release)
			}
			clipboardChanges.afterOperation()
		}
	}()
	fn()
}

func clipboardNativeValue[T any](fn func() T) T {
	if !hostReady() {
		var zero T
		return zero
	}
	return host.OnMainValue(func() T {
		var value T
		if !clipboardProviding && !clipboardStopped {
			withClipboardOperation(func() { value = fn() })
		}
		return value
	})
}

func clipboardOnMain(fn func() error) error {
	if !hostReady() {
		return errNotInitialized
	}
	err := host.ErrLoopStopped
	host.OnMain(func() {
		if clipboardStopped {
			return
		}
		withClipboardOperation(func() { err = fn() })
	})
	return err
}

func Write(data transfer.Data, options ...Options) error {
	needsApp("clipboard.Write")
	if len(options) > 1 {
		return errors.New("etch: clipboard.Write accepts at most one options value")
	}
	if slices.Contains(data.Formats(), driver.DragSessionFormat) {
		return errors.New("etch: clipboard cannot contain a process-local drag session")
	}
	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}
	return clipboardOnMain(func() error {
		if clipboardProviding {
			return ErrReentrant
		}
		l := &clipboardLifetime{onRelease: opts.OnRelease}
		// Guard native provider reentry without changing the shared data model.
		// Read() below also materializes this snapshot on the main thread.
		var items []transfer.Item
		for _, item := range data.Snapshot().Items() {
			if len(item.Formats()) == 0 {
				continue
			}
			var reps []transfer.Representation
			for _, f := range item.Formats() {
				reps = append(reps, transfer.Lazy(f, func() ([]byte, error) {
					clipboardProviding = true
					defer func() { clipboardProviding = false }()
					return item.Read(f)
				}))
			}
			items = append(items, transfer.NewItem(reps...))
		}
		err := host.Backend().Clipboard().WriteData(transfer.New(items...), opts.Concealed, l.release)
		if err != nil {
			l.onRelease = nil
			return err
		}
		l.armed = true
		if l.released {
			l.release()
		}
		return nil
	})
}

// Read copies the requested representations from the current clipboard.
// With no formats it reads all advertised representations; an empty
// clipboard returns empty data. Explicit formats select alternatives without
// invoking other providers; no matching representation is transfer.ErrFormat.
// The returned data has no native providers and is safe to keep, read from
// any goroutine, or offer in a later drag. Ownership changes during a native
// read return an error, rather than mixing contents from different owners.
func Read(formats ...transfer.Format) (transfer.Data, error) {
	needsApp("clipboard.Read")
	var data transfer.Data
	err := clipboardOnMain(func() error {
		if clipboardProviding {
			return ErrReentrant
		}
		d, err := host.Backend().Clipboard().ReadData(slices.Clone(formats))
		data = d
		return err
	})
	return data, err
}

// Formats discovers portable format names without requesting provider data.
// Use transfer.PreferredFormat to negotiate in receiver preference order.
func Formats() []transfer.Format {
	needsApp("clipboard.Formats")
	return clipboardNativeValue(func() []transfer.Format { return host.Backend().Clipboard().Formats() })
}

// ReadFormat copies one representation, coalescing text/file items as
// Data.Read does. It returns transfer.ErrFormat when it is unavailable.
func ReadFormat(format transfer.Format) ([]byte, error) {
	needsApp("clipboard.ReadFormat")
	d, err := Read(format)
	if err != nil {
		return nil, err
	}
	return d.Read(format)
}

// ReadFiles returns local paths from the clipboard's file/URI list.
// Remote URLs are ignored. No file is opened, created, moved or deleted.
func ReadFiles() ([]string, error) {
	needsApp("clipboard.ReadFiles")
	d, err := Read(transfer.FileList, transfer.URIList)
	if err != nil {
		return nil, err
	}
	return d.Files()
}

// WriteFiles copies absolute paths to the clipboard as native file URLs/lists.
func WriteFiles(paths ...string) error {
	needsApp("clipboard.WriteFiles")
	d, err := transfer.FileData(paths...)
	if err != nil {
		return err
	}
	return Write(d)
}

// Flush requests all representations of Etch's current clipboard and hands
// them to native storage, releasing lazy-provider resources on success.
// Provider errors leave ownership intact. It does nothing to another app's
// clipboard. App quitting calls it automatically, on a best-effort basis.
// Linux persistence requires a clipboard manager; without one Flush returns
// ErrPersistence after materializing providers. Window closure needs
// no flush.
func Flush() error {
	needsApp("clipboard.Flush")
	return clipboardOnMain(func() error {
		if clipboardProviding {
			return ErrReentrant
		}
		return host.Backend().Clipboard().Flush()
	})
}

// ReadText returns the plain text on the clipboard.
// On Windows it converts CRLF line endings to LF. Read(transfer.Text)
// preserves the original bytes of a registered text/plain representation.
func ReadText() string {
	needsApp("clipboard.ReadText")
	return clipboardNativeValue(func() string { return host.Backend().Clipboard().ReadText() })
}

// WriteText puts plain text on the clipboard.
func WriteText(text string) error {
	needsApp("clipboard.WriteText")
	return Write(transfer.TextData(text))
}

// ReadHTML returns the HTML on the clipboard.
func ReadHTML() string {
	needsApp("clipboard.ReadHTML")
	return clipboardNativeValue(func() string { return host.Backend().Clipboard().ReadHTML() })
}

// WriteHTML puts HTML on the clipboard. To also supply a plain-text fallback
// alongside HTML, use Write with both transfer.HTML and transfer.Text items.
func WriteHTML(markup string) error {
	needsApp("clipboard.WriteHTML")
	return Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.HTML, []byte(markup)))))
}

// ReadImage returns the image on the clipboard as PNG, or nil.
func ReadImage() []byte {
	needsApp("clipboard.ReadImage")
	return clipboardNativeValue(func() []byte { return host.Backend().Clipboard().ReadImage() })
}

// WriteImage puts a PNG image on the clipboard.
func WriteImage(data []byte) error {
	needsApp("clipboard.WriteImage")
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return err
	}
	return Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
}

// Clear empties the clipboard.
func Clear() {
	needsApp("clipboard.Clear")
	if !hostReady() {
		return
	}
	host.OnMain(func() {
		if !clipboardProviding && !clipboardStopped {
			withClipboardOperation(func() { host.Backend().Clipboard().Clear() })
		}
	})
}
