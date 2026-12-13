//go:build windows

package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procOpenFileMappingW = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")

// SHMRing is a double-buffered pagefile-backed shared-memory ring for zero-copy
// IPC frame transfers between Process B and Process A on Windows.
type SHMRing struct {
	handle   windows.Handle
	addr     uintptr
	data     []byte
	slotSize int
	owner    bool
	path     string
}

func shmMappingName(path string) (string, error) {
	if path == "" {
		return "", ErrBadPayload
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return `Local\etch-shm-` + hex.EncodeToString(sum[:]), nil
}

func winPtr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// CreateSHM creates and maps a 2-slot shared-memory ring keyed by path.
func CreateSHM(path string, slotSize int) (*SHMRing, error) {
	if slotSize <= 0 {
		slotSize = DefaultSHMSlotBytes
	}
	name, err := shmMappingName(path)
	if err != nil {
		return nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	total := uint64(slotSize) * 2
	maxSizeHigh := uint32(total >> 32)
	maxSizeLow := uint32(total)

	h, err := windows.CreateFileMapping(
		windows.InvalidHandle,
		nil,
		windows.PAGE_READWRITE,
		maxSizeHigh,
		maxSizeLow,
		namePtr,
	)
	if err != nil {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return nil, err
	}

	addr, err := windows.MapViewOfFile(h, windows.FILE_MAP_READ|windows.FILE_MAP_WRITE, 0, 0, uintptr(total))
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}

	data := unsafe.Slice((*byte)(winPtr(addr)), int(total))
	return &SHMRing{
		handle:   h,
		addr:     addr,
		data:     data,
		slotSize: slotSize,
		owner:    true,
		path:     path,
	}, nil
}

// OpenSHM opens and maps an existing 2-slot shared-memory ring keyed by path.
func OpenSHM(path string, slotSize int) (*SHMRing, error) {
	if path == "" || slotSize <= 0 {
		return nil, ErrBadPayload
	}
	name, err := shmMappingName(path)
	if err != nil {
		return nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}

	const access = uint32(windows.FILE_MAP_READ | windows.FILE_MAP_WRITE)
	r0, _, e1 := procOpenFileMappingW.Call(uintptr(access), 0, uintptr(unsafe.Pointer(namePtr)))
	if r0 == 0 {
		if errno, ok := e1.(syscall.Errno); ok && errno != 0 {
			return nil, errno
		}
		return nil, windows.ERROR_FILE_NOT_FOUND
	}
	h := windows.Handle(r0)

	total := uintptr(slotSize) * 2
	addr, err := windows.MapViewOfFile(h, access, 0, 0, total)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}

	data := unsafe.Slice((*byte)(winPtr(addr)), int(total))
	return &SHMRing{
		handle:   h,
		addr:     addr,
		data:     data,
		slotSize: slotSize,
		owner:    false,
		path:     path,
	}, nil
}

func (r *SHMRing) SlotSize() int {
	if r == nil {
		return 0
	}
	return r.slotSize
}

func (r *SHMRing) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// SlotBytes returns the mutable slice backing slot (0 or 1).
func (r *SHMRing) SlotBytes(slot int) []byte {
	if r == nil || len(r.data) == 0 || slot < 0 || slot > 1 {
		return nil
	}
	start := slot * r.slotSize
	end := start + r.slotSize
	if end > len(r.data) {
		return nil
	}
	return r.data[start:end]
}

// Close unmaps the ring view and closes the section handle.
func (r *SHMRing) Close() {
	if r == nil {
		return
	}
	r.data = nil
	if r.addr != 0 {
		_ = windows.UnmapViewOfFile(r.addr)
		r.addr = 0
	}
	if r.handle != 0 {
		_ = windows.CloseHandle(r.handle)
		r.handle = 0
	}
	r.owner = false
}
