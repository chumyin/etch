//go:build linux

package watch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	inotifyBufSize = 64 * 1024

	inotifyMask = unix.IN_CREATE |
		unix.IN_MODIFY |
		unix.IN_CLOSE_WRITE |
		unix.IN_ATTRIB |
		unix.IN_DELETE |
		unix.IN_DELETE_SELF |
		unix.IN_MOVE_SELF |
		unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO |
		unix.IN_ONLYDIR |
		unix.IN_EXCL_UNLINK
)

type linuxBackend struct {
	w         *Watcher
	inotifyFD int
	epollFD   int
	wakeFD    int

	rootSet  map[string]struct{} // canonical real root paths
	wdToReal map[int32]string
	realToWD map[string]int32

	stopping atomic.Bool
	wg       sync.WaitGroup
}

func backendSupported() bool      { return true }
func backendNativeCoalesce() bool { return false }

func startBackend(w *Watcher, _ config) (backend, error) {
	inotifyFD, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, wrapLinuxWatchErr(err)
	}
	epollFD, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		_ = unix.Close(inotifyFD)
		return nil, wrapLinuxWatchErr(err)
	}
	wakeFD, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		_ = unix.Close(epollFD)
		_ = unix.Close(inotifyFD)
		return nil, wrapLinuxWatchErr(err)
	}

	cleanupFDs := func() {
		_ = unix.Close(wakeFD)
		_ = unix.Close(epollFD)
		_ = unix.Close(inotifyFD)
	}

	if err := unix.EpollCtl(epollFD, unix.EPOLL_CTL_ADD, inotifyFD, &unix.EpollEvent{
		Events: unix.EPOLLIN,
		Fd:     int32(inotifyFD),
	}); err != nil {
		cleanupFDs()
		return nil, fmt.Errorf("watch: epoll add inotify: %w", err)
	}
	if err := unix.EpollCtl(epollFD, unix.EPOLL_CTL_ADD, wakeFD, &unix.EpollEvent{
		Events: unix.EPOLLIN,
		Fd:     int32(wakeFD),
	}); err != nil {
		cleanupFDs()
		return nil, fmt.Errorf("watch: epoll add wakeup: %w", err)
	}

	be := &linuxBackend{
		w:         w,
		inotifyFD: inotifyFD,
		epollFD:   epollFD,
		wakeFD:    wakeFD,
		rootSet:   make(map[string]struct{}, len(w.roots)),
		wdToReal:  make(map[int32]string),
		realToWD:  make(map[string]int32),
	}
	for _, r := range w.roots {
		be.rootSet[r.real] = struct{}{}
	}
	for _, r := range w.roots {
		if err := be.watchTree(r.real, false); err != nil {
			cleanupFDs()
			return nil, err
		}
	}

	be.wg.Add(1)
	go be.loop()
	return be, nil
}

func wrapLinuxWatchErr(err error) error {
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE) {
		return fmt.Errorf("%w: %w", ErrWatchLimit, err)
	}
	return fmt.Errorf("watch: %w", err)
}

func (b *linuxBackend) addWatchDir(realDir string) (wd32 int32, existed bool, err error) {
	wd, err := unix.InotifyAddWatch(b.inotifyFD, realDir, inotifyMask)
	if err != nil {
		return 0, false, wrapLinuxWatchErr(err)
	}
	wd32 = int32(wd)
	if prev, exists := b.wdToReal[wd32]; exists {
		if prev != realDir {
			// Directory was renamed in-place while retaining its watch descriptor.
			b.renameWatchedPrefix(prev, realDir)
		}
		return wd32, true, nil
	}
	b.wdToReal[wd32] = realDir
	b.realToWD[realDir] = wd32
	return wd32, false, nil
}

func (b *linuxBackend) renameWatchedPrefix(oldPrefix, newPrefix string) {
	updates := make([]struct {
		wd      int32
		oldPath string
		newPath string
	}, 0, 4)
	for wd, p := range b.wdToReal {
		if p == oldPrefix {
			updates = append(updates, struct {
				wd      int32
				oldPath string
				newPath string
			}{wd, p, newPrefix})
		} else if hasPathPrefix(p, oldPrefix) {
			updates = append(updates, struct {
				wd      int32
				oldPath string
				newPath string
			}{wd, p, newPrefix + p[len(oldPrefix):]})
		}
	}
	for _, u := range updates {
		delete(b.realToWD, u.oldPath)
	}
	for _, u := range updates {
		b.wdToReal[u.wd] = u.newPath
		b.realToWD[u.newPath] = u.wd
	}
}

func (b *linuxBackend) removeWatchedPrefix(prefix string) {
	var toRemove []struct {
		wd   int32
		path string
	}
	for wd, p := range b.wdToReal {
		if p == prefix || hasPathPrefix(p, prefix) {
			toRemove = append(toRemove, struct {
				wd   int32
				path string
			}{wd, p})
		}
	}
	for _, item := range toRemove {
		delete(b.wdToReal, item.wd)
		if b.realToWD[item.path] == item.wd {
			delete(b.realToWD, item.path)
		}
		_, _ = unix.InotifyRmWatch(b.inotifyFD, uint32(item.wd))
	}
}

// watchTree registers inotify watches on realRoot and all non-ignored
// subdirectories. When emitExisting is true (used when catching up on a newly
// created or moved-in directory), discovered children inside newly watched
// directories are emitted as OpCreate so files or nested directories created in
// the race window before InotifyAddWatch are not missed.
func (b *linuxBackend) watchTree(realRoot string, emitExisting bool) error {
	var newlyWatched map[string]struct{}
	if emitExisting {
		newlyWatched = make(map[string]struct{})
	}
	return filepath.WalkDir(realRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == realRoot && !emitExisting {
				return fmt.Errorf("watch: %w", walkErr)
			}
			// Ignore transient ENOENT/permission races on subdirectories.
			return nil
		}
		absPath := b.w.remapPath(path)
		if d.IsDir() {
			if _, isRoot := b.rootSet[path]; !isRoot && b.w.isIgnored(absPath, true) {
				return filepath.SkipDir
			}
			_, existed, err := b.addWatchDir(path)
			if err != nil {
				if errors.Is(err, ErrWatchLimit) {
					if !emitExisting {
						return err
					}
					b.w.push(Event{
						Path:     absPath,
						Op:       OpOverflow,
						IsDir:    true,
						Overflow: true,
					})
					return filepath.SkipDir
				}
				if path == realRoot && !emitExisting {
					return err
				}
				return filepath.SkipDir
			}
			if emitExisting && !existed {
				newlyWatched[path] = struct{}{}
				if path != realRoot {
					b.w.push(Event{
						Path:  absPath,
						Op:    OpCreate,
						IsDir: true,
					})
				}
			}
			return nil
		}
		if emitExisting {
			if _, parentNew := newlyWatched[filepath.Dir(path)]; parentNew && !b.w.isIgnored(absPath, false) {
				b.w.push(Event{
					Path: absPath,
					Op:   OpCreate,
				})
			}
		}
		return nil
	})
}

func (b *linuxBackend) loop() {
	defer b.wg.Done()

	buf := make([]byte, inotifyBufSize)
	var epEvents [4]unix.EpollEvent

	for {
		n, err := unix.EpollWait(b.epollFD, epEvents[:], -1)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if !b.stopping.Load() {
				b.w.fail(fmt.Errorf("watch: epoll_wait: %w", err))
			}
			return
		}
		for i := range n {
			if int(epEvents[i].Fd) == b.wakeFD {
				return
			}
		}

		for {
			if b.stopping.Load() {
				return
			}
			nr, rerr := unix.Read(b.inotifyFD, buf)
			if nr > 0 {
				b.processEvents(buf[:nr])
				continue
			}
			if rerr == nil || errors.Is(rerr, unix.EAGAIN) || errors.Is(rerr, unix.EWOULDBLOCK) {
				break
			}
			if errors.Is(rerr, unix.EINTR) {
				continue
			}
			if !b.stopping.Load() {
				b.w.fail(fmt.Errorf("watch: read inotify: %w", rerr))
			}
			return
		}
	}
}

type parsedInotify struct {
	wd     int32
	mask   uint32
	cookie uint32
	name   string
}

func (b *linuxBackend) processEvents(data []byte) {
	var parsed []parsedInotify
	movedToCookies := make(map[uint32]struct{})

	offset := 0
	for offset+unix.SizeofInotifyEvent <= len(data) {
		raw := (*unix.InotifyEvent)(unsafe.Pointer(&data[offset]))
		offset += unix.SizeofInotifyEvent
		nameLen := int(raw.Len)
		if nameLen < 0 || offset+nameLen > len(data) {
			break
		}
		var name string
		if nameLen > 0 {
			nameBytes := data[offset : offset+nameLen]
			if nul := bytes.IndexByte(nameBytes, 0); nul >= 0 {
				nameBytes = nameBytes[:nul]
			}
			name = string(nameBytes)
		}
		offset += nameLen

		ev := parsedInotify{
			wd:     raw.Wd,
			mask:   raw.Mask,
			cookie: raw.Cookie,
			name:   name,
		}
		parsed = append(parsed, ev)
		if raw.Mask&unix.IN_MOVED_TO != 0 && raw.Cookie != 0 {
			movedToCookies[raw.Cookie] = struct{}{}
		}
	}

	for _, raw := range parsed {
		if raw.mask&unix.IN_Q_OVERFLOW != 0 {
			for _, r := range b.w.roots {
				b.w.push(Event{
					Path:     r.abs,
					Op:       OpOverflow,
					IsDir:    true,
					Overflow: true,
				})
			}
			continue
		}

		if raw.mask&unix.IN_IGNORED != 0 {
			if p, ok := b.wdToReal[raw.wd]; ok {
				delete(b.wdToReal, raw.wd)
				if b.realToWD[p] == raw.wd {
					delete(b.realToWD, p)
				}
			}
			continue
		}

		dirReal, ok := b.wdToReal[raw.wd]
		if !ok {
			continue
		}

		realPath := dirReal
		if raw.name != "" {
			realPath = filepath.Join(dirReal, raw.name)
		}
		isDir := raw.mask&unix.IN_ISDIR != 0
		if raw.name == "" && (raw.mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0) {
			isDir = true
		}

		// Suppress childless DELETE_SELF/MOVE_SELF for non-root subdirectories
		// because the parent watch already delivers IN_DELETE/IN_MOVED_FROM.
		if raw.name == "" && (raw.mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0) {
			if _, isRoot := b.rootSet[dirReal]; !isRoot {
				continue
			}
		}

		absPath := b.w.remapPath(realPath)
		ignored := b.w.isIgnored(absPath, isDir)

		if isDir && raw.name != "" && (raw.mask&unix.IN_MOVED_FROM != 0) {
			// If no matching IN_MOVED_TO in this batch, the directory may have
			// moved outside the watched tree; drop its watches if it is gone.
			if _, movedInside := movedToCookies[raw.cookie]; !movedInside {
				if _, statErr := os.Lstat(realPath); errors.Is(statErr, os.ErrNotExist) {
					b.removeWatchedPrefix(realPath)
				}
			}
		}

		op := linuxMaskToOp(raw.mask)
		if op != 0 && !ignored {
			b.w.push(Event{
				Path:  absPath,
				Op:    op,
				IsDir: isDir,
			})
		}

		// Auto-watch newly created or moved-in subdirectories (including
		// catching up on entries created before InotifyAddWatch ran).
		if isDir && raw.name != "" && !ignored && (raw.mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0) {
			_ = b.watchTree(realPath, true)
		}
	}
}

func linuxMaskToOp(mask uint32) Op {
	var op Op
	if mask&unix.IN_CREATE != 0 {
		op |= OpCreate
	}
	if mask&(unix.IN_MODIFY|unix.IN_CLOSE_WRITE) != 0 {
		op |= OpWrite
	}
	if mask&(unix.IN_DELETE|unix.IN_DELETE_SELF) != 0 {
		op |= OpRemove
	}
	if mask&(unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_MOVE_SELF) != 0 {
		op |= OpRename
	}
	if mask&unix.IN_ATTRIB != 0 {
		op |= OpChmod
	}
	return op
}

func (b *linuxBackend) close() error {
	b.stopping.Store(true)
	if b.wakeFD >= 0 {
		var one uint64 = 1
		_, _ = unix.Write(b.wakeFD, unsafe.Slice((*byte)(unsafe.Pointer(&one)), 8))
	}
	b.wg.Wait()

	var firstErr error
	closeFD := func(fd *int) {
		if *fd >= 0 {
			if err := unix.Close(*fd); err != nil && firstErr == nil {
				firstErr = err
			}
			*fd = -1
		}
	}
	closeFD(&b.wakeFD)
	closeFD(&b.epollFD)
	closeFD(&b.inotifyFD)
	return firstErr
}
