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

func init() {
	host.ClipboardFlush = Clipboard.Flush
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
	if !host.PostMain(fn) {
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
	return host.OnMainValue(func() T {
		var value T
		if !clipboardProviding && !clipboardStopped {
			withClipboardOperation(func() { value = fn() })
		}
		return value
	})
}

func clipboardOnMain(fn func() error) error {
	err := host.ErrLoopStopped
	host.OnMain(func() {
		if clipboardStopped {
			return
		}
		withClipboardOperation(func() { err = fn() })
	})
	return err
}

// Module reads and writes the system clipboard.
type Module struct{}

// Clipboard is the system clipboard.
var Clipboard Module

// Write replaces the clipboard with items offering alternative serialized
// representations. It takes a fresh provider snapshot without invoking any
// providers. Providers run on the main thread at most once per write; errors
// and panics are cached. Native receivers can request them until ownership
// ends, even after the source window closes. Keep captured resources alive
// until OnRelease; prepare expensive data beforehand on a goroutine.
//
// Empty data clears the clipboard. At most one options value is allowed.
// It is safe from any goroutine. Go values from Drag(value) are never copied
// to the clipboard; offer an explicit encoding with transfer.Bytes or Lazy.
func (Module) Write(data transfer.Data, options ...Options) error {
	host.NeedsApp("Clipboard.Write")
	if len(options) > 1 {
		panic("etch: Clipboard.Write accepts at most one options value")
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
func (Module) Read(formats ...transfer.Format) (transfer.Data, error) {
	host.NeedsApp("Clipboard.Read")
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
// The older AvailableFormats method keeps its platform-specific naming convention.
func (Module) Formats() []transfer.Format {
	host.NeedsApp("Clipboard.Formats")
	return clipboardNativeValue(func() []transfer.Format { return host.Backend().Clipboard().Formats() })
}

// ReadFormat copies one representation, coalescing text/file items as
// Data.Read does. It returns transfer.ErrFormat when it is unavailable.
func (c Module) ReadFormat(format transfer.Format) ([]byte, error) {
	host.NeedsApp("Clipboard.ReadFormat")
	d, err := c.Read(format)
	if err != nil {
		return nil, err
	}
	return d.Read(format)
}

// ReadFiles returns local paths from the clipboard's file/URI list.
// Remote URLs are ignored. No file is opened, created, moved or deleted.
func (c Module) ReadFiles() ([]string, error) {
	host.NeedsApp("Clipboard.ReadFiles")
	d, err := c.Read(transfer.FileList, transfer.URIList)
	if err != nil {
		return nil, err
	}
	return d.Files()
}

// WriteFiles copies absolute paths to the clipboard as native file URLs/lists.
func (c Module) WriteFiles(paths ...string) error {
	host.NeedsApp("Clipboard.WriteFiles")
	d, err := transfer.FileData(paths...)
	if err != nil {
		return err
	}
	return c.Write(d)
}

// Flush requests all representations of Etch's current clipboard and hands
// them to native storage, releasing lazy-provider resources on success.
// Provider errors leave ownership intact. It does nothing to another app's
// clipboard. App quitting calls it automatically, on a best-effort basis.
// Linux persistence requires a clipboard manager; without one Flush returns
// ErrPersistence after materializing providers. Window closure needs
// no flush.
func (Module) Flush() error {
	host.NeedsApp("Clipboard.Flush")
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
func (Module) ReadText() string {
	host.NeedsApp("Clipboard.ReadText")
	return clipboardNativeValue(func() string { return host.Backend().Clipboard().ReadText() })
}

// WriteText puts plain text on the clipboard.
func (c Module) WriteText(text string) {
	host.NeedsApp("Clipboard.WriteText")
	_ = c.Write(transfer.TextData(text))
}

// ReadHTML returns the HTML on the clipboard.
func (Module) ReadHTML() string {
	host.NeedsApp("Clipboard.ReadHTML")
	return clipboardNativeValue(func() string { return host.Backend().Clipboard().ReadHTML() })
}

// WriteHTML puts HTML on the clipboard.
func (c Module) WriteHTML(markup string) {
	host.NeedsApp("Clipboard.WriteHTML")
	_ = c.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.HTML, []byte(markup)), transfer.Bytes(transfer.Text, []byte(markup)))))
}

// ReadImage returns the image on the clipboard as PNG, or nil.
func (Module) ReadImage() []byte {
	host.NeedsApp("Clipboard.ReadImage")
	return clipboardNativeValue(func() []byte { return host.Backend().Clipboard().ReadImage() })
}

// WriteImage puts a PNG image on the clipboard.
func (c Module) WriteImage(data []byte) error {
	host.NeedsApp("Clipboard.WriteImage")
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return err
	}
	return c.Write(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data))))
}

// Clear empties the clipboard.
func (Module) Clear() {
	host.NeedsApp("Clipboard.Clear")
	host.OnMain(func() {
		if !clipboardProviding && !clipboardStopped {
			withClipboardOperation(func() { host.Backend().Clipboard().Clear() })
		}
	})
}

// AvailableFormats lists the formats (MIME types or platform types) on the
// clipboard.
func (Module) AvailableFormats() []string {
	host.NeedsApp("Clipboard.AvailableFormats")
	return clipboardNativeValue(func() []string { return host.Backend().Clipboard().AvailableFormats() })
}
