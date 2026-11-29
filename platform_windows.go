//go:build windows && (amd64 || arm64)

package etch

import (
	winapi "golang.org/x/sys/windows"

	"github.com/ekesti/etch/internal/platform"
	win "github.com/ekesti/etch/internal/windows"
)

func newBackend() platform.Backend { return win.New() }

// contentCorners returns the radius, in DIPs, that a transparent frameless
// window rounds its own corners to on Windows 10 (Windows 11 rounds natively).
func (w *Window) contentCorners() func() float64 {
	if !w.transparent || !w.frameless || w.cornerRadius <= 0 {
		return nil
	}
	r := float64(w.cornerRadius)
	return func() float64 {
		nw := w.native
		if nw == nil || nw.CornerRadius() != 0 || nw.IsMaximized() || nw.IsFullScreen() {
			return 0
		}
		return r
	}
}

// knownFolder is the Windows known folder of a user's folder, "" when none.
func knownFolder(name PathName) string {
	id := map[PathName]*winapi.KNOWNFOLDERID{
		PathDesktop: winapi.FOLDERID_Desktop, PathDocuments: winapi.FOLDERID_Documents,
		PathDownloads: winapi.FOLDERID_Downloads, PathMusic: winapi.FOLDERID_Music,
		PathPictures: winapi.FOLDERID_Pictures, PathVideos: winapi.FOLDERID_Videos,
	}[name]
	if id == nil {
		return ""
	}
	dir, err := winapi.KnownFolderPath(id, winapi.KF_FLAG_DEFAULT)
	if err != nil {
		return ""
	}
	return dir
}
