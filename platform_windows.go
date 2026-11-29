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
func (w *Window) contentCorners() float64 {
	if !w.transparent || !w.frameless || w.cornerRadius <= 0 {
		return 0
	}
	nw := w.native
	if nw == nil || nw.CornerRadius() != 0 || nw.IsMaximized() || nw.IsFullScreen() {
		return 0
	}
	return float64(w.cornerRadius)
}

// knownFolder is the Windows known folder of a user's folder, "" when none.
func knownFolder(name PathName) string {
	var id *winapi.KNOWNFOLDERID
	switch name {
	case PathDesktop:
		id = winapi.FOLDERID_Desktop
	case PathDocuments:
		id = winapi.FOLDERID_Documents
	case PathDownloads:
		id = winapi.FOLDERID_Downloads
	case PathMusic:
		id = winapi.FOLDERID_Music
	case PathPictures:
		id = winapi.FOLDERID_Pictures
	case PathVideos:
		id = winapi.FOLDERID_Videos
	default:
		return ""
	}
	dir, err := winapi.KnownFolderPath(id, winapi.KF_FLAG_DEFAULT)
	if err != nil {
		return ""
	}
	return dir
}
