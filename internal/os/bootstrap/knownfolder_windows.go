//go:build windows && (amd64 || arm64)

package bootstrap

import winapi "golang.org/x/sys/windows"

// KnownFolder returns the Windows known folder for name ("desktop",
// "documents", "downloads", "music", "pictures", "videos"), or "" when none.
func KnownFolder(name string) string {
	var id *winapi.KNOWNFOLDERID
	switch name {
	case "desktop":
		id = winapi.FOLDERID_Desktop
	case "documents":
		id = winapi.FOLDERID_Documents
	case "downloads":
		id = winapi.FOLDERID_Downloads
	case "music":
		id = winapi.FOLDERID_Music
	case "pictures":
		id = winapi.FOLDERID_Pictures
	case "videos":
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
