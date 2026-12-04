//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// TrashItem moves path to the FreeDesktop trash without returning the
// destination path.
func TrashItem(path string) error {
	_, err := TrashItemResult(path)
	return err
}

// TrashItemResult moves path to the appropriate FreeDesktop Trash directory
// (Specification 1.0) in pure Go and returns the path where it landed inside
// the trash's files directory.
func TrashItemResult(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("etch: empty trash path")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var srcSt syscall.Stat_t
	if err := syscall.Lstat(absPath, &srcSt); err != nil {
		return "", err
	}

	realParent := filepath.Dir(absPath)
	if eval, err := filepath.EvalSymlinks(realParent); err == nil {
		realParent = eval
	}
	realPath := filepath.Join(realParent, filepath.Base(absPath))

	trashDir, relTop, err := selectTrashDir(srcSt.Dev, realParent)
	if err != nil {
		return "", err
	}

	infoDir := filepath.Join(trashDir, "info")
	filesDir := filepath.Join(trashDir, "files")
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return "", err
	}

	storedPath := absPath
	if relTop != "" {
		if rel, err := filepath.Rel(relTop, realPath); err == nil && !strings.HasPrefix(rel, "..") {
			storedPath = rel
		}
	}

	base := filepath.Base(absPath)
	if base == "" || base == "." || base == "/" {
		return "", fmt.Errorf("etch: cannot trash %q", path)
	}

	infoPath, dstPath, err := claimTrashSlot(infoDir, filesDir, base, storedPath)
	if err != nil {
		return "", err
	}
	if err := os.Rename(absPath, dstPath); err != nil {
		_ = os.Remove(infoPath)
		return "", err
	}
	return dstPath, nil
}

func selectTrashDir(srcDev uint64, realParent string) (trashDir, relTop string, err error) {
	dataHome := xdgDir("XDG_DATA_HOME", ".local/share")
	homeTrash := ""
	if dataHome != "" {
		homeTrash = filepath.Join(dataHome, "Trash")
		if err := os.MkdirAll(homeTrash, 0o700); err == nil {
			var htSt syscall.Stat_t
			if syscall.Stat(homeTrash, &htSt) == nil && htSt.Dev == srcDev {
				return homeTrash, "", nil
			}
		}
	}

	top, ok := volumeTopDir(realParent)
	if !ok {
		if homeTrash == "" {
			return "", "", fmt.Errorf("etch: cannot determine trash directory")
		}
		return homeTrash, "", nil
	}
	uid := strconv.Itoa(os.Getuid())

	// Method 1: $topdir/.Trash/$uid (only if $topdir/.Trash exists, is sticky, and not a symlink).
	shared := filepath.Join(top, ".Trash")
	if fi, err := os.Lstat(shared); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 && fi.Mode()&os.ModeSticky != 0 {
		dir := filepath.Join(shared, uid)
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return dir, top, nil
		}
	}

	// Method 2: $topdir/.Trash-$uid.
	perUser := filepath.Join(top, ".Trash-"+uid)
	if err := os.MkdirAll(perUser, 0o700); err == nil {
		return perUser, top, nil
	}

	return "", "", fmt.Errorf("etch: cannot create trash directory for volume %s", top)
}

func volumeTopDir(dir string) (string, bool) {
	var st syscall.Stat_t
	if syscall.Stat(dir, &st) != nil {
		return "", false
	}
	for dir != "/" {
		parent := filepath.Dir(dir)
		var pst syscall.Stat_t
		if syscall.Stat(parent, &pst) != nil {
			return "", false
		}
		if pst.Dev != st.Dev {
			return dir, true
		}
		dir = parent
	}
	return dir, true
}

func claimTrashSlot(infoDir, filesDir, base, storedPath string) (infoPath, dstPath string, err error) {
	content := formatTrashInfo(storedPath, time.Now())
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	for i := 0; i < 10000; i++ {
		name := base
		if i > 0 {
			name = fmt.Sprintf("%s.%d%s", stem, i+1, ext)
		}
		ip := filepath.Join(infoDir, name+".trashinfo")
		dp := filepath.Join(filesDir, name)
		f, err := os.OpenFile(ip, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", "", err
		}
		if _, werr := f.WriteString(content); werr != nil {
			_ = f.Close()
			_ = os.Remove(ip)
			return "", "", werr
		}
		if cerr := f.Close(); cerr != nil {
			_ = os.Remove(ip)
			return "", "", cerr
		}
		// Ensure target slot does not already exist in files/.
		if _, serr := os.Lstat(dp); serr == nil {
			_ = os.Remove(ip)
			continue
		}
		return ip, dp, nil
	}
	return "", "", fmt.Errorf("etch: exhausted trash filenames for %q", base)
}

func formatTrashInfo(storedPath string, when time.Time) string {
	return "[Trash Info]\nPath=" + encodeTrashPath(storedPath) + "\nDeletionDate=" + when.Format("2006-01-02T15:04:05") + "\n"
}

// encodeTrashPath percent-encodes a path per RFC 2396 while keeping '/' intact.
func encodeTrashPath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func parseTrashInfoPath(b []byte) (string, bool) {
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "Path="); ok {
			p, err := url.PathUnescape(v)
			return p, err == nil
		}
	}
	return "", false
}
