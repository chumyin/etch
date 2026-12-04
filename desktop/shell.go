package desktop

import (
	"cmp"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ekesti/etch/internal/os/host"
)

// ShellModule integrates with the desktop environment.
type ShellModule struct{}

// Shell opens URLs and files with the default applications.
var Shell ShellModule

// OpenExternal opens a URL with the default application.
func (ShellModule) OpenExternal(url string) error {
	host.NeedsApp("Shell.OpenExternal")
	return host.OnMainValue(func() error { return host.Backend().Shell().OpenExternal(url) })
}

// OpenPath opens a file or directory with the default application.
func (ShellModule) OpenPath(path string) error {
	host.NeedsApp("Shell.OpenPath")
	return host.OnMainValue(func() error { return host.Backend().Shell().OpenPath(path) })
}

// ShowItemInFolder reveals a file in the file manager.
func (ShellModule) ShowItemInFolder(path string) {
	host.NeedsApp("Shell.ShowItemInFolder")
	host.OnMain(func() { host.Backend().Shell().ShowItemInFolder(path) })
}

// TrashItem moves a file or directory to the trash or recycle bin.
func (ShellModule) TrashItem(path string) error {
	host.NeedsApp("Shell.TrashItem")
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return host.OnMainValue(func() error { return host.Backend().Shell().TrashItem(abs) })
}

// TrashItemResult moves path to the trash and returns the path inside the trash directory.
func (ShellModule) TrashItemResult(path string) (string, error) {
	host.NeedsApp("Shell.TrashItemResult")
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var trashPath string
	err = host.OnMainValue(func() error {
		trashPath, err = host.Backend().Shell().TrashItemResult(abs)
		return err
	})
	return trashPath, err
}

// PreviewItem shows path in Quick Look on macOS.
func (ShellModule) PreviewItem(path string) error {
	host.NeedsApp("Shell.PreviewItem")
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return host.OnMainValue(func() error { return host.Backend().Shell().PreviewItem(abs) })
}

// FileIcon returns the file manager icon for path as a size×size PNG image.
func (ShellModule) FileIcon(path string, size int) ([]byte, error) {
	host.NeedsApp("Shell.FileIcon")
	if size <= 0 {
		return nil, errors.New("etch: Shell.FileIcon: size must be positive")
	}
	var png []byte
	err := host.OnMainValue(func() (err error) {
		png, err = host.Backend().Shell().FileIcon(path, size)
		return err
	})
	return png, err
}

// TypeIcon returns the file manager icon for extension ext as a size×size PNG image.
func (ShellModule) TypeIcon(ext string, size int) ([]byte, error) {
	host.NeedsApp("Shell.TypeIcon")
	if size <= 0 {
		return nil, errors.New("etch: Shell.TypeIcon: size must be positive")
	}
	ext = strings.TrimPrefix(ext, ".")
	var png []byte
	err := host.OnMainValue(func() (err error) {
		png, err = host.Backend().Shell().TypeIcon(ext, size)
		return err
	})
	return png, err
}

// InstalledApp describes an installed application.
type InstalledApp struct {
	Name string
	ID   string
	Path string
}

// InstalledApps lists applications installed on the computer sorted by name.
func (ShellModule) InstalledApps() ([]InstalledApp, error) {
	host.NeedsApp("Shell.InstalledApps")
	if !host.IsMainThread() {
		host.WaitReady()
	}
	found, err := host.Backend().Applications()
	if err != nil {
		return nil, err
	}
	apps := make([]InstalledApp, len(found))
	for i, a := range found {
		apps[i] = InstalledApp(a)
	}
	slices.SortStableFunc(apps, func(a, b InstalledApp) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Path, b.Path))
	})
	return apps, nil
}

// LaunchApp launches app or brings it to the front.
func (ShellModule) LaunchApp(app InstalledApp) error {
	host.NeedsApp("Shell.LaunchApp")
	if app.Path == "" {
		return errors.New("etch: Shell.LaunchApp: the app has no path")
	}
	return host.OnMainValue(func() error { return host.Backend().Shell().OpenApplication(app.Path) })
}

// DefaultApp returns the default handler application for url.
func (ShellModule) DefaultApp(url string) (InstalledApp, error) {
	host.NeedsApp("Shell.DefaultApp")
	if !host.IsMainThread() {
		host.WaitReady()
	}
	type result struct {
		app InstalledApp
		err error
	}
	res := host.OnMainValue(func() result {
		app, err := host.Backend().Shell().DefaultApp(url)
		return result{app: InstalledApp(app), err: err}
	})
	return res.app, res.err
}

// Beep plays the system alert sound.
func (ShellModule) Beep() {
	host.NeedsApp("Shell.Beep")
	host.OnMain(func() { host.Backend().Shell().Beep() })
}
