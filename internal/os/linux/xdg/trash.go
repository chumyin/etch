//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type trashTarget struct {
	infoFD   int
	filesFD  int
	filesDir string
	relTop   string
}

func (t *trashTarget) close() {
	if t == nil {
		return
	}
	if t.infoFD >= 0 {
		_ = unix.Close(t.infoFD)
		t.infoFD = -1
	}
	if t.filesFD >= 0 {
		_ = unix.Close(t.filesFD)
		t.filesFD = -1
	}
}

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
	base := filepath.Base(absPath)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", fmt.Errorf("etch: cannot trash %q", path)
	}

	srcParent := filepath.Dir(absPath)
	srcDirFD, err := unix.Open(srcParent, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Close(srcDirFD) }()

	var srcSt unix.Stat_t
	if err := unix.Fstatat(srcDirFD, base, &srcSt, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", err
	}

	realParent := srcParent
	if eval, err := filepath.EvalSymlinks(srcParent); err == nil {
		realParent = eval
	}
	realPath := filepath.Join(realParent, base)

	euid := uint32(os.Geteuid())
	trash, err := openTrashTarget(srcSt.Dev, realParent, euid)
	if err != nil {
		return "", err
	}
	defer trash.close()

	storedPath := absPath
	if trash.relTop != "" {
		if rel, err := filepath.Rel(trash.relTop, realPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			storedPath = rel
		}
	}

	return moveToTrashSlot(srcDirFD, base, trash, storedPath)
}

func openTrashTarget(srcDev uint64, realParent string, euid uint32) (*trashTarget, error) {
	if target, sameDev, err := openHomeTrash(srcDev, euid); sameDev {
		return target, err
	}
	top, ok := volumeTopDir(realParent)
	if !ok {
		return nil, fmt.Errorf("etch: cannot determine trash directory")
	}
	return openVolumeTrash(top, srcDev, euid)
}

func openHomeTrash(srcDev uint64, euid uint32) (target *trashTarget, sameDev bool, err error) {
	dataHome := xdgDir("XDG_DATA_HOME", ".local/share")
	if dataHome == "" {
		return nil, false, nil
	}
	if err := os.MkdirAll(dataHome, 0o700); err != nil {
		return nil, false, nil
	}
	dataHomeFD, err := unix.Open(dataHome, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, false, nil
	}
	defer func() { _ = unix.Close(dataHomeFD) }()

	var dhSt unix.Stat_t
	if err := unix.Fstat(dataHomeFD, &dhSt); err != nil {
		return nil, false, nil
	}
	trashPath := filepath.Join(dataHome, "Trash")
	if dhSt.Dev == srcDev {
		t, err := openTrashHierarchyAt(dataHomeFD, "Trash", trashPath, srcDev, euid, true, true)
		return t, true, err
	}
	if t, err := openTrashHierarchyAt(dataHomeFD, "Trash", trashPath, srcDev, euid, true, false); err == nil {
		return t, true, nil
	}
	return nil, false, nil
}

func openVolumeTrash(top string, srcDev uint64, euid uint32) (*trashTarget, error) {
	topFD, err := unix.Open(top, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = unix.Close(topFD) }()

	var topSt unix.Stat_t
	if err := unix.Fstat(topFD, &topSt); err != nil {
		return nil, err
	}
	if topSt.Dev != srcDev {
		return nil, fmt.Errorf("etch: volume top %s is on a different device", top)
	}

	uid := strconv.FormatUint(uint64(euid), 10)

	// Method 1: $topdir/.Trash/$uid (only if $topdir/.Trash exists, is not a
	// symlink, stays on srcDev, has sticky bit set, and its per-user hierarchy
	// passes ownership, no-symlink, and permission checks).
	if sharedFD, err := unix.Openat(topFD, ".Trash", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0); err == nil {
		var sharedSt unix.Stat_t
		if unix.Fstat(sharedFD, &sharedSt) == nil &&
			sharedSt.Mode&unix.S_IFMT == unix.S_IFDIR &&
			sharedSt.Dev == srcDev &&
			sharedSt.Mode&unix.S_ISVTX != 0 {
			if t, err := openTrashHierarchyAt(sharedFD, uid, filepath.Join(top, ".Trash", uid), srcDev, euid, true, true); err == nil {
				_ = unix.Close(sharedFD)
				t.relTop = top
				return t, nil
			}
		}
		_ = unix.Close(sharedFD)
	}

	// Method 2: $topdir/.Trash-$uid.
	t, err := openTrashHierarchyAt(topFD, ".Trash-"+uid, filepath.Join(top, ".Trash-"+uid), srcDev, euid, true, true)
	if err == nil {
		t.relTop = top
		return t, nil
	}
	return nil, fmt.Errorf("etch: cannot open safe trash directory for volume %s: %w", top, err)
}

func openTrashHierarchyAt(parentFD int, name, trashPath string, wantDev uint64, euid uint32, checkDev, create bool) (*trashTarget, error) {
	trashFD, trashSt, err := openOrCreateOwnedDirAt(parentFD, name, euid, wantDev, checkDev, create)
	if err != nil {
		return nil, fmt.Errorf("etch: unsafe trash directory %s: %w", trashPath, err)
	}
	defer func() { _ = unix.Close(trashFD) }()

	infoFD, _, err := openOrCreateOwnedDirAt(trashFD, "info", euid, trashSt.Dev, true, true)
	if err != nil {
		return nil, fmt.Errorf("etch: unsafe trash info directory %s: %w", filepath.Join(trashPath, "info"), err)
	}
	filesFD, _, err := openOrCreateOwnedDirAt(trashFD, "files", euid, trashSt.Dev, true, true)
	if err != nil {
		_ = unix.Close(infoFD)
		return nil, fmt.Errorf("etch: unsafe trash files directory %s: %w", filepath.Join(trashPath, "files"), err)
	}
	return &trashTarget{
		infoFD:   infoFD,
		filesFD:  filesFD,
		filesDir: filepath.Join(trashPath, "files"),
	}, nil
}

func openOrCreateOwnedDirAt(parentFD int, name string, euid uint32, wantDev uint64, checkDev, create bool) (int, unix.Stat_t, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(parentFD, name, flags, 0)
	if errors.Is(err, unix.ENOENT) && create {
		if mkerr := unix.Mkdirat(parentFD, name, 0o700); mkerr != nil && !errors.Is(mkerr, unix.EEXIST) {
			return -1, unix.Stat_t{}, mkerr
		}
		fd, err = unix.Openat(parentFD, name, flags, 0)
	}
	if err != nil {
		return -1, unix.Stat_t{}, err
	}
	st, err := verifyOwnedDir(fd, euid, wantDev, checkDev)
	if err != nil {
		_ = unix.Close(fd)
		return -1, unix.Stat_t{}, err
	}
	return fd, st, nil
}

func verifyOwnedDir(fd int, euid uint32, wantDev uint64, checkDev bool) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return st, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return st, fmt.Errorf("not a directory")
	}
	if st.Uid != euid {
		return st, fmt.Errorf("owned by uid %d, want %d", st.Uid, euid)
	}
	if st.Mode&0o022 != 0 {
		return st, fmt.Errorf("writable by group or others (mode %#o)", st.Mode&0o7777)
	}
	if checkDev && st.Dev != wantDev {
		return st, fmt.Errorf("cross-device directory")
	}
	return st, nil
}

func volumeTopDir(dir string) (string, bool) {
	var st unix.Stat_t
	if unix.Stat(dir, &st) != nil {
		return "", false
	}
	for dir != "/" {
		parent := filepath.Dir(dir)
		var pst unix.Stat_t
		if unix.Stat(parent, &pst) != nil {
			return "", false
		}
		if pst.Dev != st.Dev {
			return dir, true
		}
		dir = parent
	}
	return dir, true
}

func moveToTrashSlot(srcDirFD int, srcBase string, trash *trashTarget, storedPath string) (string, error) {
	content := formatTrashInfo(storedPath, time.Now())
	ext := filepath.Ext(srcBase)
	stem := strings.TrimSuffix(srcBase, ext)
	if stem == "" {
		stem, ext = srcBase, ""
	}
	for i := range 10000 {
		name := srcBase
		if i > 0 {
			name = fmt.Sprintf("%s.%d%s", stem, i+1, ext)
		}
		infoName := name + ".trashinfo"
		if err := createTrashInfoAt(trash.infoFD, infoName, content); err != nil {
			if errors.Is(err, unix.EEXIST) {
				continue
			}
			return "", err
		}
		err := renameNoReplaceAt(srcDirFD, srcBase, trash.filesFD, name)
		if err == nil {
			return filepath.Join(trash.filesDir, name), nil
		}
		_ = unix.Unlinkat(trash.infoFD, infoName, 0)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		return "", err
	}
	return "", fmt.Errorf("etch: exhausted trash filenames for %q", srcBase)
}

func createTrashInfoAt(infoFD int, infoName, content string) error {
	fd, err := unix.Openat(infoFD, infoName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), infoName)
	_, werr := f.WriteString(content)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = unix.Unlinkat(infoFD, infoName, 0)
		if werr != nil {
			return werr
		}
		return cerr
	}
	return nil
}

func renameNoReplaceAt(srcDirFD int, srcBase string, dstDirFD int, dstName string) error {
	err := unix.Renameat2(srcDirFD, srcBase, dstDirFD, dstName, unix.RENAME_NOREPLACE)
	if err == nil || (!errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP)) {
		return err
	}
	var st unix.Stat_t
	if serr := unix.Fstatat(srcDirFD, srcBase, &st, unix.AT_SYMLINK_NOFOLLOW); serr != nil {
		return serr
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		if lerr := unix.Linkat(srcDirFD, srcBase, dstDirFD, dstName, 0); lerr == nil {
			if uerr := unix.Unlinkat(srcDirFD, srcBase, 0); uerr != nil {
				_ = unix.Unlinkat(dstDirFD, dstName, 0)
				return uerr
			}
			return nil
		} else if errors.Is(lerr, unix.EEXIST) {
			return unix.EEXIST
		}
	}
	var dstSt unix.Stat_t
	if serr := unix.Fstatat(dstDirFD, dstName, &dstSt, unix.AT_SYMLINK_NOFOLLOW); serr == nil {
		return unix.EEXIST
	} else if !errors.Is(serr, unix.ENOENT) {
		return serr
	}
	return unix.Renameat(srcDirFD, srcBase, dstDirFD, dstName)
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
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "Path="); ok {
			p, err := url.PathUnescape(v)
			return p, err == nil
		}
	}
	return "", false
}
